// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package generate

import (
	"fmt"
	"log/slog"

	"github.com/go-swagger/go-swagger/cmd/swagger/internal/diag"
	"github.com/go-swagger/go-swagger/generator"
)

// CodeFailed marks the error that stopped a generate command. The command returns this error too.
const CodeFailed generator.Code = "cmd.failed"

// Codes of the diagnostics of the generate commands.
const (
	codeDeprecatedOption generator.Code = "cmd.deprecated-option"
	codeIgnoredOption    generator.Code = "cmd.ignored-option"
	codeImports          generator.Code = "cmd.imports"
	codeLinkedPackages   generator.Code = "cmd.linked-packages"
)

// diagnosticCallback returns the callback set with SetOnDiagnostic, or one that logs according to the diagnostics
// options of the command. reportsErrors is false when the callback drops errors: with --quiet.
func diagnosticCallback(s sharedCommand) (onDiagnostic func(generator.Diagnostic), reportsErrors bool, err error) {
	if onDiagnostic = s.diagnosticHandler(); onDiagnostic != nil {
		return onDiagnostic, true, nil
	}

	logger, err := diag.New(s.diagnosticOptions())
	if err != nil {
		return nil, false, err
	}

	return generatorDiagnosticHandler(logger), logger.Enabled(diag.SeverityError), nil
}

// generatorDiagnosticHandler builds the OnDiagnostic callback that routes generator diagnostics to logger.
func generatorDiagnosticHandler(logger *diag.Logger) func(generator.Diagnostic) {
	return func(d generator.Diagnostic) {
		severity := generatorSeverity(d.Severity)
		if !logger.Enabled(severity) {
			return
		}

		attrs := []slog.Attr{slog.String("diagnostic", string(d.Code))}
		if d.Location != "" {
			attrs = append(attrs, slog.String("location", d.Location))
		}

		logger.Log(severity, d.Message, attrs...)
	}
}

// generatorSeverity maps a generator severity to a [diag.Severity].
func generatorSeverity(severity generator.Severity) diag.Severity {
	switch severity {
	case generator.SeverityError:
		return diag.SeverityError
	case generator.SeverityWarning:
		return diag.SeverityWarning
	case generator.SeverityInfo:
		return diag.SeverityInfo
	default:
		return diag.SeverityHint
	}
}

// report sends a diagnostic of the command to the callback of opts, if any.
func reportf(opts *generator.GenOpts, severity generator.Severity, code generator.Code, format string, args ...any) {
	if opts.OnDiagnostic == nil {
		return
	}

	opts.OnDiagnostic(generator.Diagnostic{Severity: severity, Code: code, Message: fmt.Sprintf(format, args...)})
}

// deprecated warns that a deprecated option is ignored.
func deprecated(opts *generator.GenOpts, option string) {
	reportf(opts, generator.SeverityWarning, codeDeprecatedOption, "deprecated option %s is ignored", option)
}
