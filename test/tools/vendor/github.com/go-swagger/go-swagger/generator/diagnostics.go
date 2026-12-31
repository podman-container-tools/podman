// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package generator

import (
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
)

// Severity of a [Diagnostic], lowest first: hint < info < warning < error.
type Severity int

const (
	// SeverityHint marks a decision the generator took that a spec author may not expect, such as a renamed type.
	SeverityHint Severity = iota
	// SeverityInfo marks a fact about the run, such as its summary.
	SeverityInfo
	// SeverityWarning marks a part of the spec the generator skipped or worked around.
	SeverityWarning
	// SeverityError marks a part of the spec the generator could not handle, while it went on with the rest.
	SeverityError
)

// String returns the name of the severity: hint, info, warning or error.
func (s Severity) String() string {
	switch s {
	case SeverityHint:
		return "hint"
	case SeverityInfo:
		return "info"
	case SeverityWarning:
		return "warning"
	case SeverityError:
		return "error"
	default:
		return fmt.Sprintf("severity(%d)", int(s))
	}
}

// Code identifies the kind of a [Diagnostic]. Codes start with "codegen.".
type Code string

// Codes of the diagnostics of the generator.
const (
	// CodeSummary marks the summary of a run, at the info level.
	CodeSummary Code = "codegen.summary"
	// CodeModule marks a note about the go.mod of the target, with --init-module or --tidy.
	CodeModule Code = "codegen.module"
	// CodeSkippedFile marks a file the renderer did not write, at the info level: the template writes it once
	// (skip_exists), and it exists.
	CodeSkippedFile Code = "codegen.skipped-file"
	// CodeTemplateOverride marks a template in --template-dir that replaces no built-in template.
	CodeTemplateOverride Code = "codegen.template-override"
	// CodeInvalidExtension marks a vendor extension (x-go-name, x-go-type, x-go-custom-tag, x-go-file) that the
	// generator skipped.
	CodeInvalidExtension Code = "codegen.invalid-extension"
	// CodeExternalType marks the spec type the generator inferred for an external type, at the hint level.
	CodeExternalType Code = "codegen.external-type"
	// CodeMultipleTypes marks a schema with several types, of which the generator keeps the first one.
	CodeMultipleTypes Code = "codegen.multiple-types"
	// CodeIncompatibleValidation marks a validation that does not fit the type, which the generator skipped.
	CodeIncompatibleValidation Code = "codegen.incompatible-validation"
	// CodeEmptySchema marks an empty schema the generator skipped, in additionalProperties or allOf.
	CodeEmptySchema Code = "codegen.empty-schema"
	// CodeRequiredDefault marks a required property with a default value or readOnly.
	CodeRequiredDefault Code = "codegen.required-default"
	// CodeAllOfConflict marks an allOf whose members conflict: arrays, which cannot be serialized, a value that
	// an inlined member sets differently from the composed schema, or a member that YAML cannot inline.
	CodeAllOfConflict Code = "codegen.allof-conflict"
	// CodeAllOfRequired marks a required name in an allOf member that the generated code does not enforce: no inline
	// member declares the property.
	CodeAllOfRequired Code = "codegen.allof-required"
	// CodeAllOfAdditionalProperties marks additionalProperties: false on an allOf or one of its members, with
	// --strict-additional-properties. JSON Schema rejects the properties of the other members; the generated code
	// rejects only the keys that no member declares.
	CodeAllOfAdditionalProperties Code = "codegen.allof-additional-properties"
	// CodeInvalidParameter marks a parameter the generator skipped: no name, or an invalid "in".
	CodeInvalidParameter Code = "codegen.invalid-parameter"
	// CodeOperationRenamed marks an operation the generator named after its method and path, at the hint level:
	// another operation has the same operationId. It is a warning when that name is taken too, and gets a number.
	CodeOperationRenamed Code = "codegen.operation-renamed"
	// CodeParameterRenamed marks a name the generator changed to tell apart the parameters of an operation, at the hint
	// level: two parameters with the same name in different locations, or a parameter that takes the name of a field
	// of the parameters struct, such as timeout.
	CodeParameterRenamed Code = "codegen.parameter-renamed"
	// CodeNameConflict marks a property, a parameter or a header that the generator renamed: its Go name is the name
	// of a method or a field that the templates generate on the same type, e.g. a property validate and the method
	// Validate, or is the Go name of another one, e.g. my-prop and my_prop. It also marks a security scheme renamed
	// because another scheme has the same Go name. With [GenOpts.StopOnNameConflict], the conflict is an error.
	CodeNameConflict Code = "codegen.name-conflict"
	// CodeUndecodableMedia marks a body or response schema that no media type of the operation can decode.
	CodeUndecodableMedia Code = "codegen.undecodable-media"
	// CodeInexactInteger marks an integer enum value of 2^53 or more: the spec is read with float64 numbers, which may
	// have rounded it.
	CodeInexactInteger Code = "codegen.inexact-integer"
	// CodeInvalidValue marks an enum value or the default of an enum that does not validate against its schema. No
	// value can match such an enum value, and the init function of the generated code may panic when it decodes it.
	CodeInvalidValue Code = "codegen.invalid-value"
	// CodePolymorphism marks a definition the generator leaves out of the polymorphic hierarchies: it has several
	// polymorphic parents, declares another discriminator than its root, or is its own ancestor. At the info level, it
	// marks a subtype that becomes an intermediate type with the discriminator it inherits.
	CodePolymorphism Code = "codegen.polymorphism"
	// CodeUnknownFormat marks a format the generator ignored, at the info level: the Go type is the one of the swagger
	// type, e.g. string or int64.
	CodeUnknownFormat Code = "codegen.unknown-format"
	// CodeUnusedFormat marks a format of the configuration file that the spec does not use, at the info level.
	CodeUnusedFormat Code = "codegen.unused-format"
	// CodeRegisteredFormat marks a format of the configuration file that is also registered by a package or a plugin. At the info
	// level, it lists the keys that the file omits, set from the registered Go type. It is a warning when the file gives the
	// format another Go type.
	CodeRegisteredFormat Code = "codegen.registered-format"
)

// Diagnostic is an observation of the generator about the spec or the run.
//
// Errors that stop the generation are returned, not reported as diagnostics.
type Diagnostic struct {
	Severity Severity
	Code     Code
	Message  string

	// Location is a JSON pointer into the analyzed spec, such as "/definitions/Pet/properties/name", or empty when
	// the diagnostic is about the run. The analyzed spec is flattened: an inline schema may live under a definition the
	// flattener added.
	Location string
}

// String formats the diagnostic as "location: severity: message [code]".
func (d Diagnostic) String() string {
	location := d.Location
	if location == "" {
		location = "-"
	}

	return fmt.Sprintf("%s: %s: %s [%s]", location, d.Severity, d.Message, d.Code)
}

// diagnostics delivers diagnostics to the callback of [GenOpts.OnDiagnostic].
//
// It serializes the calls: parallel rendering reports from several goroutines. A nil *diagnostics, or one without a
// callback, drops every diagnostic.
type diagnostics struct {
	mx       sync.Mutex
	callback func(Diagnostic)
	seen     map[Diagnostic]struct{}

	// counts since the last summary
	written    atomic.Int64 // files
	models     atomic.Int64
	operations atomic.Int64
	packages   atomic.Int64 // operation groups
}

func newDiagnostics(callback func(Diagnostic)) *diagnostics {
	return &diagnostics{callback: callback, seen: make(map[Diagnostic]struct{})}
}

// report delivers diagnostic, once: the generator resolves a schema several times, and drops the repeats.
func (d *diagnostics) report(diagnostic Diagnostic) {
	if d == nil || d.callback == nil {
		return
	}

	d.mx.Lock()
	defer d.mx.Unlock()

	if _, repeated := d.seen[diagnostic]; repeated {
		return
	}
	d.seen[diagnostic] = struct{}{}

	d.callback(diagnostic)
}

// reportf delivers a diagnostic with a formatted message.
func (d *diagnostics) reportf(severity Severity, code Code, location, format string, args ...any) {
	if d == nil || d.callback == nil {
		return
	}

	d.report(Diagnostic{Severity: severity, Code: code, Location: location, Message: fmt.Sprintf(format, args...)})
}

// fileWritten counts a file the renderer wrote, for the summary of the run.
func (d *diagnostics) fileWritten() {
	if d == nil {
		return
	}

	d.written.Add(1)
}

// rendered counts a model, an operation or an operation group, for the summary of the run.
func (d *diagnostics) rendered(counter *atomic.Int64) {
	if d == nil {
		return
	}

	counter.Add(1)
}

// summarize reports the summary of a successful run and resets the counts. It returns err.
//
// The summary gives the number of files written, then the number of models, operations and operation packages
// rendered, when not zero: "wrote 44 files in "./api": 3 models, 12 operations in 4 packages".
func (g *GenOpts) summarize(err error) error {
	if err != nil || g.diagnostics == nil {
		return err
	}

	d := g.diagnostics
	written, models, operations, packages := d.written.Swap(0), d.models.Swap(0), d.operations.Swap(0), d.packages.Swap(0)
	if g.DumpData {
		return nil
	}

	var parts []string
	if models > 0 {
		parts = append(parts, plural(models, "model"))
	}
	if operations > 0 {
		ops := plural(operations, "operation")
		if packages > 0 {
			ops += " in " + plural(packages, "package")
		}
		parts = append(parts, ops)
	}

	message := fmt.Sprintf("wrote %s in %q", plural(written, "file"), g.Target)
	if len(parts) > 0 {
		message += ": " + strings.Join(parts, ", ")
	}
	d.report(Diagnostic{Severity: SeverityInfo, Code: CodeSummary, Message: message})

	return nil
}

// plural returns n and noun, with an s when n is not 1.
func plural(n int64, noun string) string {
	if n == 1 {
		return "1 " + noun
	}

	return fmt.Sprintf("%d %ss", n, noun)
}

// pointerTo returns the JSON pointer made of tokens, such as /paths/~1pets/get for "paths", "/pets", "get".
func pointerTo(tokens ...string) string {
	var b strings.Builder
	for _, token := range tokens {
		b.WriteByte('/')
		b.WriteString(pointerEscaper.Replace(token))
	}

	return b.String()
}

var pointerEscaper = strings.NewReplacer("~", "~0", "/", "~1") //nolint:gochecknoglobals // stateless replacer
