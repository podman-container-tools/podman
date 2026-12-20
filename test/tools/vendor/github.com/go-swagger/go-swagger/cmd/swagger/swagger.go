// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"io"
	"log"
	"os"

	flags "github.com/jessevdk/go-flags"

	"github.com/go-swagger/go-swagger/cmd/swagger/commands"
	"github.com/go-swagger/go-swagger/cmd/swagger/commands/generate"
	"github.com/go-swagger/go-swagger/cmd/swagger/internal/diag"
)

var opts struct {
	// General options applicable to all commands
	Quiet   func()       `description:"silence logs"          long:"quiet"      short:"q"`
	LogFile func(string) `description:"redirect logs to file" long:"log-output" value-name:"LOG-FILE"`
	// Version bool `long:"version" short:"v" description:"print the version of the command"`
}

func main() {
	var doc docCommand
	parser, err := register(&doc)
	if err != nil {
		log.Fatal(err)
	}

	clone, err := register(&doc)
	if err != nil {
		log.Fatal(err)
	}
	doc.parser = clone

	if len(os.Args) > 1 && (os.Args[1] == completeRequest || os.Args[1] == completeNoDescRequest) {
		if err = completeScriptRequest(parser, os.Args[2:], os.Args[1] == completeNoDescRequest, os.Stdout); err != nil {
			os.Exit(1)
		}

		return
	}

	if args, ok := bashCompletionArgs(os.Getenv); ok {
		if err = completeBashCommand(parser, args, os.Stdout); err != nil {
			os.Exit(1)
		}

		return
	}

	if err = run(parser, os.Args[1:]); err != nil {
		os.Exit(1)
	}
}

// printError prints err as go-flags does with its PrintErrors option: help on stdout, other errors on stderr. It
// skips an error that a command logged as a diagnostic.
func printError(err error) {
	if diag.IsReported(err) {
		return
	}

	if flagsErr, ok := errors.AsType[*flags.Error](err); ok && flagsErr.Type == flags.ErrHelp {
		fmt.Fprintln(os.Stdout, err)

		return
	}

	fmt.Fprintln(os.Stderr, err)
}

func register(doc *docCommand) (*flags.Parser, error) {
	// run prints the errors, and leaves out those a command logged as a diagnostic
	parser := flags.NewNamedParser("swagger", flags.HelpFlag|flags.PassDoubleDash)
	_, err := parser.AddGroup("Application Options", "", &opts)
	if err != nil {
		return nil, err
	}

	parser.ShortDescription = "helps you keep your API well described"
	parser.LongDescription = `
Swagger tries to support you as best as possible when building APIs.

It aims to represent the contract of your API with a language agnostic description of your application in json or yaml.
`
	_, err = parser.AddCommand("validate", "validate the swagger document", "validate the provided swagger document against a swagger spec", &commands.ValidateSpec{})
	if err != nil {
		return nil, err
	}

	verifyCommand, err := parser.AddCommand(
		"verify",
		"check generated files",
		"Check for missing or out-of-date generated files.",
		&struct{}{},
	)
	if err != nil {
		return nil, err
	}
	verifyServer, err := verifyCommand.AddCommand(
		"server",
		"check generated server files",
		"Check for missing or out-of-date generated server files. Supply the swagger document as a positional argument or with --spec.",
		&generate.VerifyServer{},
	)
	if err != nil {
		return nil, err
	}
	verifyServer.FindOptionByLongName("spec").Description = "the spec file to verify against, as an alternative to the positional argument"

	_, err = parser.AddCommand("init", "initialize a spec document", "initialize a swagger spec document", &commands.InitCmd{})
	if err != nil {
		return nil, err
	}

	_, err = parser.AddCommand("version", "print the version of go-swagger", "print the version of the swagger command you're running", &commands.PrintVersion{})
	if err != nil {
		return nil, err
	}

	_, err = parser.AddCommand("serve", "serve spec and docs", "serve a spec and swagger or redoc documentation ui", &commands.ServeCmd{})
	if err != nil {
		return nil, err
	}

	_, err = parser.AddCommand("expand", "expand $ref fields in a swagger spec", "expands the $refs in a swagger document to inline schemas", &commands.ExpandSpec{})
	if err != nil {
		return nil, err
	}

	_, err = parser.AddCommand("flatten", "flattens a swagger document", "expand the remote references in a spec and move inline schemas to definitions, after flattening there are no complex inlined anymore", &commands.FlattenSpec{})
	if err != nil {
		return nil, err
	}

	_, err = parser.AddCommand("mixin", "merge swagger documents", "merge additional specs into first/primary spec by copying their paths and definitions", &commands.MixinSpec{})
	if err != nil {
		return nil, err
	}

	_, err = parser.AddCommand("diff", "diff swagger documents", "diff specs showing which changes will break existing clients", &commands.DiffCommand{})
	if err != nil {
		return nil, err
	}

	markdown := &generate.Markdown{} // shares its options with its subcommand "site"
	generateCmd := &commands.Generate{Markdown: markdown}
	genpar, err := parser.AddCommand("generate", "generate go code", "generate go code for the swagger spec file", generateCmd)
	if err != nil {
		return nil, err
	}
	for _, cmd := range genpar.Commands() {
		switch cmd.Name {
		case "spec":
			cmd.ShortDescription = "generate a swagger spec document from a go application"
			cmd.LongDescription = cmd.ShortDescription
		case "client":
			cmd.ShortDescription = "generate all the files for a client library"
			cmd.LongDescription = cmd.ShortDescription
		case "server":
			cmd.ShortDescription = "generate all the files for a server application"
			cmd.LongDescription = cmd.ShortDescription
		case "model":
			cmd.ShortDescription = "generate one or more models from the swagger spec"
			cmd.LongDescription = cmd.ShortDescription
		case "support":
			cmd.ShortDescription = "generate supporting files like the http server and the api builder"
			cmd.LongDescription = cmd.ShortDescription
		case "operation":
			cmd.ShortDescription = "generate one or more server operations from the swagger spec"
			cmd.LongDescription = cmd.ShortDescription
		case "markdown":
			cmd.ShortDescription = "generate a markdown representation from the swagger spec"
			cmd.LongDescription = cmd.ShortDescription

			cmd.SubcommandsOptional = true
			const siteDescription = "generate a folder of markdown pages for Hugo from the swagger spec"
			if _, err = cmd.AddCommand("site", siteDescription, siteDescription, generate.NewMarkdownSite(markdown)); err != nil {
				return nil, err
			}
		case "cli":
			cmd.ShortDescription = "generate a command line client tool from the swagger spec"
			cmd.LongDescription = cmd.ShortDescription
		}
	}

	_, err = parser.AddCommand("completion", "print the shell completion script", completionLongDescription, &completionCommand{})
	if err != nil {
		return nil, err
	}

	_, err = parser.AddCommand("doc", "generate CLI usage documentation as markdown", "", doc)
	if err != nil {
		return nil, err
	}

	return parser, nil
}

func run(parser *flags.Parser, args []string) error {
	opts.Quiet = func() {
		log.SetOutput(io.Discard)
		diag.SetQuiet()
	}

	opts.LogFile = func(logfile string) {
		f, err := os.Create(logfile)
		if err != nil {
			log.Fatalf("cannot write to file %s: %v", logfile, err)
		}
		log.SetOutput(f)
		diag.SetOutput(f)
	}

	_, err := parser.ParseArgs(args)
	if err != nil {
		printError(err)
	}

	return err
}
