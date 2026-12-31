// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package commands

import (
	"context"
	"fmt"
	"log"
	"runtime/debug"
	"strings"

	flags "github.com/jessevdk/go-flags"

	"github.com/go-swagger/go-swagger/cmd/swagger/internal/custombuild"
	"github.com/go-swagger/go-swagger/cmd/swagger/internal/selfupdate"
	"github.com/go-swagger/go-swagger/generator"
)

// Build is a command that builds a swagger, or a Go plugin, with the formats and the template functions of other packages.
type Build struct {
	With   []string       `description:"a package that exports RegisterFormats, AddFuncs, or both. Repeat it to add several"          long:"with"   required:"true" value-name:"PACKAGE"`
	Output flags.Filename `description:"the file to write"                                                                            long:"output" required:"true" short:"o"`
	Plugin bool           `description:"build a Go plugin for this swagger, instead of a new swagger. Needs a swagger built with cgo" long:"plugin"`
	Source flags.Filename `description:"build this go-swagger source directory, instead of the version of this swagger"               long:"source"`
	Keep   bool           `description:"keep the generated module, and print its directory"                                           long:"keep"`
}

// Execute this command.
func (b *Build) Execute(args []string) error {
	if len(args) > 0 {
		return fmt.Errorf("unexpected arguments %q: give each package with --with", args)
	}

	info, _ := debug.ReadBuildInfo()
	builder := custombuild.Builder{
		Packages: b.With,
		Output:   string(b.Output),
		Plugin:   b.Plugin,
		Version:  buildVersion(Version, Commit, moduleVersion()),
		Source:   string(b.Source),
		Info:     info,
		Keep:     b.Keep,
		Logf:     log.Printf,

		CheckPlugin: generator.CheckPlugin,
	}
	if err := builder.Build(context.Background()); err != nil {
		return fmt.Errorf("swagger build: %w", err)
	}

	return nil
}

// buildVersion returns the version of go-swagger to build again, or an empty string for a development build.
//
// It is the release stamped in the binary, or else the commit stamped there, as in the docker image of master, or else the
// version of the module.
func buildVersion(version, commit, module string) string {
	if version != "" {
		if tag, err := selfupdate.Canonical(version); err == nil && strings.HasSuffix(tag, strings.TrimSpace(version)) {
			return tag // Canonical drops the suffix of git describe: such a build is not the release
		}

		return commit
	}

	if strings.Contains(module, "+dirty") {
		return "" // built from a checkout with local changes
	}

	return module
}
