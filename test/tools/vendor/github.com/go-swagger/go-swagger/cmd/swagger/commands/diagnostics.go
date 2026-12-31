// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package commands

import (
	"log/slog"

	"github.com/go-openapi/analysis"

	"github.com/go-swagger/go-swagger/cmd/swagger/internal/diag"
)

// withDiagnostics adds the diagnostics options to a command that reports the diagnostics of go-openapi/analysis.
type withDiagnostics struct {
	Diagnostics diag.Options `group:"Diagnostics"`

	onDiagnostic func(analysis.Diagnostic)
}

// SetOnDiagnostic sends the diagnostics of the command to fn instead of logging them.
func (w *withDiagnostics) SetOnDiagnostic(fn func(analysis.Diagnostic)) {
	w.onDiagnostic = fn
}

// diagnosticCallback returns the callback set with SetOnDiagnostic, or one that logs according to the diagnostics options.
func (w *withDiagnostics) diagnosticCallback() (func(analysis.Diagnostic), error) {
	if w.onDiagnostic != nil {
		return w.onDiagnostic, nil
	}

	logger, err := diag.New(w.Diagnostics)
	if err != nil {
		return nil, err
	}

	return func(d analysis.Diagnostic) {
		attrs := []slog.Attr{slog.String("diagnostic", string(d.Code))}
		if d.Location != "" {
			attrs = append(attrs, slog.String("location", d.Location))
		}

		logger.Log(analysisSeverity(d.Severity), d.Message, attrs...)
	}, nil
}

// analysisSeverity maps a severity of go-openapi/analysis to a [diag.Severity].
func analysisSeverity(severity analysis.Severity) diag.Severity {
	switch severity {
	case analysis.SeverityError:
		return diag.SeverityError
	case analysis.SeverityWarning:
		return diag.SeverityWarning
	case analysis.SeverityInfo:
		return diag.SeverityInfo
	default:
		return diag.SeverityHint
	}
}
