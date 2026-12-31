// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package commands

import (
	"errors"
	"fmt"
	"log"
	"strings"

	"github.com/go-openapi/validate"

	"github.com/go-swagger/go-swagger/cmd/swagger/internal/linked"
	"github.com/go-swagger/go-swagger/cmd/swagger/internal/yamlflags"
	"github.com/go-swagger/go-swagger/generator"
)

const (
	// Output messages.
	missingArgMsg  = "the validate command requires the swagger document url to be specified"
	validSpecMsg   = "\nThe swagger spec at %q is valid against swagger specification %s\n"
	invalidSpecMsg = "\nThe swagger spec at %q is invalid against swagger specification %s.\nSee errors below:\n"
	warningSpecMsg = "\nThe swagger spec at %q showed up some valid but possibly unwanted constructs."
)

// ValidateSpec is a command that validates a swagger document
// against the swagger specification.
type ValidateSpec struct {
	yamlflags.Flags
	validatePlugin

	// SchemaURL string `long:"schema" description:"The schema url to use" default:"http://swagger.io/v2/schema.json"`
	SkipWarnings bool `description:"when present will not show up warnings upon validation"                    long:"skip-warnings"`
	StopOnError  bool `description:"when present will not continue validation after critical errors are found" long:"stop-on-error"`
}

// Usage documents the spec argument in the help message.
//
// It replaces the "[validate-OPTIONS]" placeholder the flags parser renders by default.
func (c ValidateSpec) Usage() string {
	return "[validate-OPTIONS] {spec}"
}

// Execute validates the spec.
func (c *ValidateSpec) Execute(args []string) error {
	if len(args) == 0 {
		return errors.New(missingArgMsg)
	}

	swaggerDoc := args[0] // #nosec G602 -- false positive: the length of args is checked above

	specDoc, err := c.Spec(swaggerDoc)
	if err != nil {
		return err
	}

	formats, err := generator.RegistryWithPlugin(c.pluginPath(), linked.Formats()...)
	if err != nil {
		return err
	}

	// Attempts to report about all errors
	validate.SetContinueOnErrors(!c.StopOnError)

	v := validate.NewSpecValidator(specDoc.Schema(), formats, validate.WithPathLoader(c.DocLoader()))
	result, _ := v.Validate(specDoc) // returns fully detailed result with errors and warnings

	if result.IsValid() {
		log.Printf(validSpecMsg, swaggerDoc, specDoc.Version())
	}
	if result.HasWarnings() {
		log.Printf(warningSpecMsg, swaggerDoc)
		if !c.SkipWarnings {
			log.Printf("See warnings below:\n")
			for _, desc := range result.Warnings {
				log.Printf("- WARNING: %s\n", desc.Error())
			}
		}
	}
	if result.HasErrors() {
		var buf strings.Builder
		fmt.Fprintf(&buf, invalidSpecMsg, swaggerDoc, specDoc.Version())
		for _, desc := range result.Errors {
			fmt.Fprintf(&buf, "- %s\n", desc.Error())
		}
		return errors.New(buf.String())
	}

	return nil
}
