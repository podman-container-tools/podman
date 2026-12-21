// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package commands

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"

	flags "github.com/jessevdk/go-flags"

	"github.com/go-openapi/go-yaml/ast"
	"github.com/go-openapi/go-yaml/codec"
	"github.com/go-openapi/spec"

	"github.com/go-swagger/go-swagger/cmd/swagger/internal/yamlflags"
)

const readableMode fs.FileMode = 0o644 & fs.ModePerm

// ExpandSpec is a command that expands the $refs in a swagger document.
//
// There are no specific options for this expansion.
type ExpandSpec struct {
	yamlflags.Flags

	Compact bool           `description:"applies to JSON formatted specs. When present, doesn't prettify the json" long:"compact"`
	Output  flags.Filename `description:"the file to write to"                                                     long:"output"  short:"o"`
	Format  string         `choice:"yaml"                                                                          choice:"json"  default:"json" description:"the format for the spec document" long:"format"`
}

// Usage documents the spec argument in the help message.
//
// It replaces the "[expand-OPTIONS]" placeholder the flags parser renders by default.
func (c ExpandSpec) Usage() string {
	return "[expand-OPTIONS] {spec}"
}

// Execute expands the spec.
func (c *ExpandSpec) Execute(args []string) error {
	if len(args) != 1 {
		return errors.New("expand command requires the single swagger document url to be specified")
	}

	swaggerDoc := args[0]
	specDoc, err := c.Spec(swaggerDoc)
	if err != nil {
		return err
	}

	exp, err := specDoc.Expanded()
	if err != nil {
		return err
	}

	return writeToFile(exp.Spec(), !c.Compact, c.Format, string(c.Output))
}

var defaultWriter io.Writer = os.Stdout

func writeToFile(swspec *spec.Swagger, pretty bool, format string, output string) error {
	var (
		b   []byte
		err error
	)
	asJSON := format == "json"
	log.Println("format = ", format)

	switch {
	case pretty && asJSON:
		b, err = json.MarshalIndent(swspec, "", "  ")
	case asJSON:
		b, err = json.Marshal(swspec)
	default:
		b, err = marshalAsYAML(swspec)
	}

	if err != nil {
		return err
	}

	switch output {
	case "", "-":
		_, e := fmt.Fprintf(defaultWriter, "%s\n", b)
		return e
	default:
		return os.WriteFile(output, b, readableMode) // #nosec G306 -- a spec is meant to be readable by all
	}
}

// marshalAsYAML converts the spec to YAML, with the keys in the order of its JSON and numbers as JSON writes them.
func marshalAsYAML(swspec *spec.Swagger) ([]byte, error) {
	const indent = 4

	b, err := json.Marshal(swspec)
	if err != nil {
		return nil, err
	}

	return codec.FromJSON(b, ast.WithIndent(indent), ast.WithIndentSequence(true))
}
