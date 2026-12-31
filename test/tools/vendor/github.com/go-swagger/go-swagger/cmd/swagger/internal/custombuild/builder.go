// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package custombuild

import (
	"bytes"
	"context"
	"debug/buildinfo"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
)

const (
	swaggerModule = "github.com/go-swagger/go-swagger"
	commandPath   = swaggerModule + "/cmd/swagger"

	mainFile = "main.go"
	filePerm = 0o600
	dirPerm  = 0o755
)

// Builder builds a swagger or a plugin with other packages.
type Builder struct {
	// Packages holds the packages to add, as go list accepts them: import paths, or paths such as ./custom.
	Packages []string

	// Dir is a directory of the module that has or requires the packages. It defaults to the current directory.
	Dir string

	// Output is the file to write.
	Output string

	// Plugin selects a plugin instead of a new swagger.
	Plugin bool

	// Version is the version of go-swagger to build: a tag or a commit. It is not used when Source is set, nor for a plugin.
	Version string

	// Source is a directory with the source of go-swagger, which replaces Version.
	Source string

	// Info describes the running binary, which loads the plugin.
	Info *debug.BuildInfo

	// CheckPlugin loads a plugin in the running binary, and returns an error if this binary can't use it.
	CheckPlugin func(path string) error

	// Keep leaves the generated module on disk.
	Keep bool

	// Logf prints what the user needs to know. It may be nil.
	Logf func(format string, args ...any)
}

// Build writes [Builder.Output], after it has checked that the new binary starts, or that the plugin loads.
func (b *Builder) Build(ctx context.Context) error {
	if len(b.Packages) == 0 {
		return errors.New("a package is required")
	}
	if b.Plugin {
		if err := checkPluginSupport(b.Info); err != nil {
			return err
		}
	}

	user, err := findModules(ctx, b.Dir)
	if err != nil {
		return err
	}
	packages, err := findPackages(ctx, b.Dir, b.Packages)
	if err != nil {
		return err
	}
	content, err := b.manifest(user, packages)
	if err != nil {
		return err
	}
	output, err := b.outputPath(user)
	if err != nil {
		return err
	}
	if err = b.checkOutput(output); err != nil {
		return err
	}

	dir, err := os.MkdirTemp("", "swagger-build-")
	if err != nil {
		return err
	}
	if b.Keep {
		b.logf("the generated module is in %s", dir)

		return b.buildAndCheck(ctx, dir, content, output)
	}

	return errors.Join(b.buildAndCheck(ctx, dir, content, output), os.RemoveAll(dir))
}

// buildAndCheck builds the module in dir, and moves the result to output if it works.
//
// The result stays in a directory next to output until then: a move needs the same file system, and Linux may forbid to run
// programs from the temporary directory.
func (b *Builder) buildAndCheck(ctx context.Context, dir string, content manifest, output string) (err error) {
	parent := filepath.Dir(output)
	if err = os.MkdirAll(parent, dirPerm); err != nil {
		return err
	}
	staging, err := os.MkdirTemp(parent, ".swagger-build-")
	if err != nil {
		return err
	}
	defer func() {
		err = errors.Join(err, os.RemoveAll(staging))
	}()

	built := filepath.Join(staging, filepath.Base(output))
	if err = b.compile(ctx, dir, content, built); err != nil {
		return err
	}
	if err = b.check(ctx, built, content.user); err != nil {
		return err
	}

	return os.Rename(built, output)
}

// check loads the plugin, or runs the new swagger, which checks its formats when it starts.
func (b *Builder) check(ctx context.Context, built string, user *modules) error {
	if b.Plugin {
		return b.CheckPlugin(built)
	}

	if target := user.target; target != runtime.GOOS+"/"+runtime.GOARCH {
		b.logf("the new swagger is for %s and can't run here: its formats are not checked", target)

		return nil
	}

	out, err := exec.CommandContext(ctx, built, "version").CombinedOutput()
	if err != nil {
		return fmt.Errorf("the new swagger does not start: %w\n%s", err, bytes.TrimSpace(out))
	}

	return nil
}

// checkOutput returns an error if the output is a file that go did not build, such as a spec.
func (b *Builder) checkOutput(output string) error {
	info, err := os.Stat(output)
	if errors.Is(err, os.ErrNotExist) || (err == nil && info.Size() == 0) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err = buildinfo.ReadFile(output); err != nil {
		return fmt.Errorf("the output %s exists, and is not a Go binary: %w", output, err)
	}

	return nil
}

// manifest describes the go.mod to generate.
func (b *Builder) manifest(user *modules, packages []userPackage) (manifest, error) {
	if b.Plugin {
		return manifest{path: commandPath + "/plugin", user: user, packages: packages, pinned: b.Info.Deps}, nil
	}

	source, err := b.sourceDir(user)
	if err != nil {
		return manifest{}, err
	}

	return manifest{path: commandPath + "/custom", user: user, packages: packages, version: b.Version, source: source}, nil
}

// compile writes the module in dir and builds it.
func (b *Builder) compile(ctx context.Context, dir string, content manifest, output string) error {
	mainSource, err := renderMain(content.packages, b.Plugin)
	if err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(dir, mainFile), mainSource, filePerm); err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(dir, "go.sum"), content.user.sums(content.source), filePerm); err != nil {
		return err
	}
	if err = writeGoMod(dir, content); err != nil {
		return err
	}

	args, env := b.buildArgs(output)
	if b.Plugin {
		content.excluded, err = newerVersions(ctx, dir, env, content.pinned)
		if err != nil {
			return err
		}
		if err = writeGoMod(dir, content); err != nil {
			return err
		}
	}

	_, err = runGo(ctx, dir, env, args...)
	if err != nil && strings.Contains(err.Error(), mainFile+":") { // the generated code does not compile
		return fmt.Errorf("%w\n%s", err, signatureHint(content.packages))
	}

	return err
}

func writeGoMod(dir string, content manifest) error {
	goMod, err := content.render()
	if err != nil {
		return err
	}

	return os.WriteFile(filepath.Join(dir, "go.mod"), goMod, filePerm)
}

// buildArgs returns the arguments of the go command, and its environment on top of the one of the process.
//
// The generated go.mod lists the direct requirements only: -mod=mod adds the rest.
func (b *Builder) buildArgs(output string) (args, env []string) {
	args = []string{"build", "-mod=mod", "-o", output}
	env = []string{"GOWORK=off"}

	if b.Plugin {
		flags, settings := pluginSettings(b.Info)
		args = append(args, "-buildmode=plugin")
		args = append(args, flags...)
		env = append(env, settings...)
	} else {
		args = append(args, "-ldflags=-s -w")
	}

	return append(args, "."), env
}

// sourceDir returns the directory with the source of go-swagger, or an empty string to use a version.
//
// When the user works in go-swagger itself, that module is the source.
func (b *Builder) sourceDir(user *modules) (string, error) {
	if b.Source != "" {
		source, err := filepath.Abs(b.Source)
		if err != nil {
			return "", err
		}
		if _, err := os.Stat(filepath.Join(source, "cmd", "swagger", "main.go")); err != nil {
			return "", fmt.Errorf("no source of go-swagger in %s: %w", source, err)
		}

		return source, nil
	}

	for _, main := range user.main {
		if main.Path == swaggerModule {
			return main.Dir, nil
		}
	}

	if b.Version == "" {
		return "", errors.New("this swagger is a development build, without a version to build again: " +
			"give the directory of the go-swagger source with --source")
	}

	return "", nil
}

func (b *Builder) outputPath(user *modules) (string, error) {
	if b.Output == "" {
		return "", errors.New("an output file is required")
	}

	output, err := filepath.Abs(b.Output)
	if err != nil {
		return "", err
	}
	if info, err := os.Stat(output); err == nil && info.IsDir() {
		return "", fmt.Errorf("the output %s is a directory: give the path of a file", output)
	}
	if !b.Plugin && user.exe != "" && !strings.EqualFold(filepath.Ext(output), user.exe) {
		output += user.exe // Windows does not run a file without it
	}

	return output, nil
}

// signatureHint completes an error of the compiler with the functions that a package may export.
func signatureHint(packages []userPackage) string {
	paths := make([]string, 0, len(packages))
	for _, pkg := range packages {
		paths = append(paths, pkg.ImportPath)
	}

	return fmt.Sprintf("swagger build expects these functions in %s:\n\t%s\n\t%s",
		strings.Join(paths, ", "), registerFormatsSignature, addFuncsSignature)
}

func (b *Builder) logf(format string, args ...any) {
	if b.Logf != nil {
		b.Logf(format, args...)
	}
}
