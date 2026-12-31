// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package commands

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"

	"github.com/go-swagger/go-swagger/cmd/swagger/internal/linked"
	"github.com/go-swagger/go-swagger/cmd/swagger/internal/selfupdate"
)

const (
	swaggerModule = "github.com/go-swagger/go-swagger"

	customUpgradeHint = "this binary was built by swagger build: install the new release, then run its swagger build again"
)

var (
	// Version for the swagger command.
	Version string
	// Commit for the swagger command.
	Commit string
)

// PrintVersion the command.
type PrintVersion struct {
	Check bool `description:"check GitHub for a newer release" long:"check"`

	// for tests
	updater *selfupdate.Updater
	exe     string
	out     io.Writer
}

// Execute this command.
func (p *PrintVersion) Execute(_ []string) error {
	out := p.writer()

	switch {
	case Version != "":
		// released version
		fmt.Fprintln(out, "version:", Version)
		fmt.Fprintln(out, "commit:", Commit)
	case moduleVersion() != "":
		// built from source, with module (e.g. go install)
		fmt.Fprintln(out, "version:", moduleVersion())
		fmt.Fprintln(out, "commit:", fmt.Sprintf("(unknown, mod sum: %q)", moduleSum()))
	default:
		// built from source, local repo
		fmt.Fprintln(out, "dev")
	}

	for _, pkg := range linked.Packages() {
		fmt.Fprintln(out, "package:", pkg.Path)
	}

	if !p.Check {
		return nil
	}

	return p.check(context.Background(), out)
}

func (p *PrintVersion) check(ctx context.Context, out io.Writer) error {
	latest, err := updaterOrDefault(p.updater).Latest(ctx)
	if err != nil {
		return err
	}

	install := selfupdate.Classify(executableOrDefault(p.exe))
	current := runningVersion()
	if current == "" {
		fmt.Fprintf(out, "the latest release is %s: this development build has no version to compare\n", latest)
		printUpgrade(out, install)

		return nil
	}

	newer, err := selfupdate.Newer(current, latest)
	if err != nil {
		return err
	}

	if !newer {
		fmt.Fprintln(out, "swagger is up to date")

		return nil
	}

	fmt.Fprintf(out, "a newer release is available: %s\n", latest)
	printUpgrade(out, install)

	return nil
}

func printUpgrade(out io.Writer, install selfupdate.Install) {
	if len(linked.Packages()) > 0 {
		fmt.Fprintln(out, customUpgradeHint)

		return
	}

	if install == selfupdate.InstallFile {
		fmt.Fprintln(out, "run swagger self-update to install it")

		return
	}

	fmt.Fprintln(out, install.Hint())
}

func (p *PrintVersion) writer() io.Writer {
	if p.out != nil {
		return p.out
	}

	return os.Stdout
}

// runningVersion returns the version stamped at build time, or else the version of the module built by go install.
// It returns an empty string for a development build.
func runningVersion() string {
	if Version != "" {
		return Version
	}

	return moduleVersion()
}

// buildModule returns the module of go-swagger in the running binary, or nil if it is unknown.
//
// It is a dependency in a binary that swagger build made. It has no version when it comes from a directory.
func buildModule(info *debug.BuildInfo) *debug.Module {
	if info.Main.Path == swaggerModule {
		return &info.Main
	}

	for _, dep := range info.Deps {
		if dep.Path == swaggerModule && dep.Replace == nil {
			return dep
		}
	}

	return nil
}

func moduleVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}

	module := buildModule(info)
	if module == nil || module.Version == "(devel)" {
		return ""
	}

	return module.Version
}

func moduleSum() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}

	module := buildModule(info)
	if module == nil {
		return ""
	}

	return module.Sum
}

func updaterOrDefault(u *selfupdate.Updater) *selfupdate.Updater {
	if u != nil {
		return u
	}

	return selfupdate.New()
}

// executableOrDefault returns exe, or else the path of the running binary, with symbolic links resolved.
func executableOrDefault(exe string) string {
	if exe != "" {
		return exe
	}

	exe, err := os.Executable()
	if err != nil {
		return ""
	}

	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		return resolved
	}

	return exe
}
