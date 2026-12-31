// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package commands

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"

	"github.com/go-swagger/go-swagger/cmd/swagger/internal/linked"
	"github.com/go-swagger/go-swagger/cmd/swagger/internal/selfupdate"
)

// ErrSelfUpdate is returned when swagger self-update cannot replace the running binary.
var ErrSelfUpdate = errors.New("self-update")

// SelfUpdate is a command that replaces the running binary with a release binary from GitHub.
type SelfUpdate struct {
	Version string `description:"install this release instead of the latest one, such as v0.38.0"                    long:"version"`
	DryRun  bool   `description:"download and check the release binary, but do not replace the running one"          long:"dry-run"`
	Force   bool   `description:"replace a binary installed by a package or Homebrew, or reinstall the same version" long:"force"`

	// for tests
	updater *selfupdate.Updater
	exe     string
	goos    string
	goarch  string
	out     io.Writer
}

// Execute this command.
func (c *SelfUpdate) Execute(_ []string) error {
	return c.run(context.Background())
}

func (c *SelfUpdate) run(ctx context.Context) error {
	out := c.writer()
	if len(linked.Packages()) > 0 {
		return fmt.Errorf("%w: %s", ErrSelfUpdate, customUpgradeHint)
	}

	exe := executableOrDefault(c.exe)
	if exe == "" {
		return fmt.Errorf("%w: cannot find the path of the running binary", ErrSelfUpdate)
	}

	if err := selfupdate.RemoveOld(exe); err != nil {
		return fmt.Errorf("%w: %w", ErrSelfUpdate, err)
	}

	install := selfupdate.Classify(exe)
	if install != selfupdate.InstallFile && !c.Force {
		return fmt.Errorf("%w: %s, or use --force", ErrSelfUpdate, install.Hint())
	}

	updater := updaterOrDefault(c.updater)
	tag, err := c.target(ctx, updater)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrSelfUpdate, err)
	}

	current := runningVersion()
	if reason := c.skip(current, tag); reason != "" {
		fmt.Fprintln(out, reason)

		return nil
	}

	goos, goarch := c.platform()
	binary, err := updater.Download(ctx, tag, goos, goarch)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrSelfUpdate, err)
	}

	if c.DryRun {
		fmt.Fprintf(out, "downloaded swagger %s and checked its sha256: dry run, %s is not replaced\n", tag, exe)

		return nil
	}

	if err := selfupdate.Replace(exe, binary); err != nil {
		return fmt.Errorf("%w: %w", ErrSelfUpdate, err)
	}

	from := current
	if from == "" {
		from = "a development build"
	}
	fmt.Fprintf(out, "replaced %s (%s) with swagger %s\n", exe, from, tag)

	return nil
}

// skip returns why the update is not needed, or an empty string. It never skips with --force, or when the running
// version is unknown. It skips an older release only when --version does not ask for it.
func (c *SelfUpdate) skip(current, tag string) string {
	if current == "" || c.Force {
		return ""
	}

	canonical, err := selfupdate.Canonical(current)
	if err != nil {
		return ""
	}

	if canonical == tag {
		return "swagger " + tag + " is already installed"
	}

	if c.Version == "" {
		if newer, err := selfupdate.Newer(canonical, tag); err == nil && !newer {
			return "swagger is up to date: running " + current + ", latest release " + tag
		}
	}

	return ""
}

// target returns the release to install: the one given by --version, or else the latest one.
func (c *SelfUpdate) target(ctx context.Context, updater *selfupdate.Updater) (string, error) {
	if c.Version != "" {
		return selfupdate.Canonical(c.Version)
	}

	return updater.Latest(ctx)
}

func (c *SelfUpdate) platform() (string, string) {
	goos, goarch := c.goos, c.goarch
	if goos == "" {
		goos = runtime.GOOS
	}

	if goarch == "" {
		goarch = runtime.GOARCH
	}

	return goos, goarch
}

func (c *SelfUpdate) writer() io.Writer {
	if c.out != nil {
		return c.out
	}

	return os.Stdout
}
