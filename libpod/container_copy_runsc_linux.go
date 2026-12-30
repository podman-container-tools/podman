//go:build !remote && linux

package libpod

import (
	"archive/tar"
	"bufio"
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/sirupsen/logrus"
	"go.podman.io/podman/v6/libpod/define"
	"go.podman.io/podman/v6/pkg/copy"
	"go.podman.io/storage/pkg/archive"
)

func (c *Container) useExecForCopy() bool {
	if c.state.State != define.ContainerStateRunning {
		return false
	}
	return c.isRunsc()
}

func execTarCommand(absPath, origPath string) []string {
	if absPath == "/" || path.Base(origPath) == "." {
		args := []string{"tar", "-cf", "-"}
		if absPath == "/" {
			args = append(args, "--exclude=dev", "--exclude=proc", "--exclude=sys")
		}
		return append(args, "-C", absPath, ".")
	}
	return []string{"tar", "-cf", "-", "-C", path.Dir(absPath), path.Base(absPath)}
}

func parseStatOutput(containerPath, raw string) (*define.FileInfo, error) {
	metaRaw, targetRaw, ok := strings.Cut(raw, "\x00")
	if !ok {
		return nil, fmt.Errorf("unexpected stat output for %q: %q", containerPath, raw)
	}
	meta := strings.TrimSuffix(metaRaw, "\n")
	resolvedTarget := strings.TrimSuffix(targetRaw, "\n")

	parts := strings.SplitN(meta, "|", 4)
	if len(parts) != 4 {
		return nil, fmt.Errorf("unexpected stat format for %q: %q", containerPath, meta)
	}
	fileType, sizeStr, modeStr, mtimeStr := parts[0], parts[1], parts[2], parts[3]

	size, err := strconv.ParseInt(sizeStr, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("parsing size %q for %q: %w", sizeStr, containerPath, err)
	}
	perm, err := strconv.ParseUint(modeStr, 8, 32)
	if err != nil {
		return nil, fmt.Errorf("parsing mode %q for %q: %w", modeStr, containerPath, err)
	}
	mtimeSec, err := strconv.ParseInt(mtimeStr, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("parsing mtime %q for %q: %w", mtimeStr, containerPath, err)
	}

	mode := fs.FileMode(perm)
	isDir := fileType == "directory"
	if isDir {
		mode |= fs.ModeDir
	} else if fileType == "symbolic link" {
		mode |= fs.ModeSymlink
		if resolvedTarget == "" {
			resolvedTarget = containerPath
		}
	}

	absTarget := copy.PreserveBasePath(containerPath, resolvedTarget)
	return &define.FileInfo{
		IsDir:      isDir,
		Name:       path.Base(absTarget),
		Size:       size,
		Mode:       mode,
		ModTime:    time.Unix(mtimeSec, 0),
		LinkTarget: absTarget,
	}, nil
}

func (c *Container) statViaExec(containerPath, absPath, name string) (*define.FileInfo, error) {
	logrus.Debugf("Container stat via exec for %q (resolved: %q) on container %q (ID: %s)", containerPath, absPath, name, c.ID())

	var stdout, stderr bytes.Buffer
	cfg := &ExecConfig{
		Command: []string{
			"sh", "-c",
			`p="$1"; stat -c '%F|%s|%a|%Y' "$p" || exit $?; printf '\0'; readlink -f "$p" 2>/dev/null || readlink "$p" 2>/dev/null || true`,
			"--", absPath,
		},
		AttachStdout: true,
		AttachStderr: true,
	}
	streams := &define.AttachStreams{
		OutputStream: &stdout,
		ErrorStream:  &stderr,
		AttachOutput: true,
		AttachError:  true,
	}

	exitCode, err := c.Exec(cfg, streams, nil, nil)
	if err != nil {
		return nil, fmt.Errorf("exec stat on container %s: %w", c.ID(), err)
	}
	if exitCode != 0 {
		errMsg := strings.TrimSpace(stderr.String())
		if strings.Contains(strings.ToLower(errMsg), "no such file or directory") {
			return nil, copy.ErrENOENT
		}
		return nil, fmt.Errorf("stat %q on container %s failed (exit %d): %s", containerPath, c.ID(), exitCode, errMsg)
	}

	return parseStatOutput(containerPath, stdout.String())
}

func applyRename(name string, rename map[string]string) string {
	clean := path.Clean(strings.TrimPrefix(name, "./"))
	for oldName, newName := range rename {
		oldClean := path.Clean(strings.TrimPrefix(oldName, "./"))
		if clean == oldClean {
			return newName
		}
		if strings.HasPrefix(clean, oldClean+"/") {
			return newName + strings.TrimPrefix(clean, oldClean)
		}
	}
	return name
}

func rewriteTarStream(r io.Reader, rename map[string]string) io.ReadCloser {
	pr, pw := io.Pipe()
	go func() {
		tr := tar.NewReader(r)
		tw := tar.NewWriter(pw)
		for {
			hdr, err := tr.Next()
			if err == io.EOF {
				_ = pw.CloseWithError(tw.Close())
				return
			}
			if err != nil {
				_ = tw.Close()
				_ = pw.CloseWithError(err)
				return
			}
			hdr.Name = applyRename(hdr.Name, rename)
			if hdr.Typeflag == tar.TypeLink {
				hdr.Linkname = applyRename(hdr.Linkname, rename)
			}
			if err := tw.WriteHeader(hdr); err != nil {
				_ = tw.Close()
				_ = pw.CloseWithError(err)
				return
			}
			if hdr.Size > 0 {
				if _, err := io.Copy(tw, tr); err != nil {
					_ = tw.Close()
					_ = pw.CloseWithError(err)
					return
				}
			}
		}
	}()
	return pr
}

func (c *Container) copyFromArchiveViaExec(containerPath string, chown, noOverwriteDirNonDir bool, rename map[string]string, reader io.Reader) (func() error, error) {
	target := c.pathAbs(containerPath)
	user := c.config.User
	logrus.Debugf("Container copy *to* %q (resolved: %q) via exec on container %q (ID: %s)", containerPath, target, c.Name(), c.ID())

	decompressed, err := archive.DecompressStream(reader)
	if err != nil {
		return nil, err
	}

	tarCmd := []string{"tar", "-xf", "-", "-C", target}
	if chown {
		tarCmd = []string{"tar", "-xof", "-", "-C", target}
	}
	_ = noOverwriteDirNonDir

	return func() error {
		defer decompressed.Close()

		var input io.Reader = decompressed
		if len(rename) > 0 {
			rewritten := rewriteTarStream(decompressed, rename)
			defer rewritten.Close()
			input = rewritten
		}

		var stderr bytes.Buffer
		cfg := &ExecConfig{
			Command:      tarCmd,
			AttachStdin:  true,
			AttachStderr: true,
		}
		if chown {
			cfg.User = user
		}
		streams := &define.AttachStreams{
			InputStream: bufio.NewReader(input),
			ErrorStream: &stderr,
			AttachInput: true,
			AttachError: true,
		}

		exitCode, err := c.Exec(cfg, streams, nil, nil)
		if err != nil {
			return fmt.Errorf("exec tar extract on container %s: %w", c.ID(), err)
		}
		if exitCode != 0 {
			return fmt.Errorf("tar extract into %q on container %s failed (exit %d): %s", containerPath, c.ID(), exitCode, strings.TrimSpace(stderr.String()))
		}
		return nil
	}, nil
}

func (c *Container) copyToArchiveViaExec(containerPath string, writer io.Writer) (func() error, error) {
	absPath := c.pathAbs(containerPath)
	if containerPath == "/" {
		absPath = "/"
	}
	cmd := execTarCommand(absPath, containerPath)
	logrus.Debugf("Container copy *from* %q (resolved: %q) via exec (%v) on container %q (ID: %s)", containerPath, absPath, cmd, c.Name(), c.ID())

	return func() error {
		var stderr bytes.Buffer
		cfg := &ExecConfig{
			Command:      cmd,
			AttachStdout: true,
			AttachStderr: true,
		}
		streams := &define.AttachStreams{
			OutputStream: writer,
			ErrorStream:  &stderr,
			AttachOutput: true,
			AttachError:  true,
		}

		exitCode, err := c.Exec(cfg, streams, nil, nil)
		if err != nil {
			return fmt.Errorf("exec tar create on container %s: %w", c.ID(), err)
		}
		if exitCode != 0 {
			errMsg := strings.TrimSpace(stderr.String())
			if strings.Contains(strings.ToLower(errMsg), "no such file or directory") {
				return copy.ErrENOENT
			}
			return fmt.Errorf("tar create from %q on container %s failed (exit %d): %s", containerPath, c.ID(), exitCode, errMsg)
		}
		return nil
	}, nil
}
