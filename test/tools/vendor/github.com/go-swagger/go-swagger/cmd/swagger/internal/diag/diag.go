// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

// Package diag routes the diagnostics of a command to a [slog.Logger].
//
// Every command that reports diagnostics embeds [Options] and builds its [Logger] with [New]. Each kind of diagnostic
// (codescan, generator) is mapped to a [Severity] and logged through [Logger.Log], which drops what is below the
// minimum severity.
package diag

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"sync"

	"github.com/SladkyCitron/slogcolor"
)

// Severity of a diagnostic, lowest first: hint < info < warning < error.
type Severity int

const (
	// SeverityHint marks a decision the tool took that a spec or code author may not expect.
	SeverityHint Severity = iota
	// SeverityInfo marks a fact worth reporting, such as the summary of a run.
	SeverityInfo
	// SeverityWarning marks something the tool skipped or worked around.
	SeverityWarning
	// SeverityError marks something the tool could not handle.
	SeverityError
)

// String returns the name of the severity, as accepted by --min-severity.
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

// ParseSeverity returns the [Severity] named s.
func ParseSeverity(s string) (Severity, error) {
	for sev := SeverityHint; sev <= SeverityError; sev++ {
		if sev.String() == s {
			return sev, nil
		}
	}

	return SeverityInfo, fmt.Errorf("unknown severity %q: expect hint, info, warning or error", s)
}

// Options are the diagnostic flags shared by commands.
type Options struct {
	Quiet       bool   `description:"mute diagnostics on stderr"             long:"quiet"     short:"q"`
	Colorized   bool   `description:"enable colorized diagnostics on stderr" long:"colorized"`
	MinSeverity string `choice:"hint"                                        choice:"info"    choice:"warning" choice:"error" default:"info" description:"the lowest severity of the diagnostics shown" long:"min-severity"` //nolint:staticcheck // SA5008: go-flags reads repeated choice tags
}

// global settings from the root command options, see [SetQuiet] and [SetOutput].
var global struct {
	mx     sync.Mutex
	quiet  bool
	output io.Writer
}

// SetQuiet mutes the diagnostics of every [Logger] built afterwards (root option -q).
func SetQuiet() {
	global.mx.Lock()
	defer global.mx.Unlock()

	global.quiet = true
}

// SetOutput sends the diagnostics of every colorized [Logger] built afterwards to w (root option --log-output).
//
// A [Logger] that is not colorized writes through [slog.Default], which follows the output of the standard logger.
func SetOutput(w io.Writer) {
	global.mx.Lock()
	defer global.mx.Unlock()

	global.output = w
}

// Logger logs diagnostics at or above a minimum severity.
type Logger struct {
	logger *slog.Logger
	min    Severity
	quiet  bool
}

// New builds a [Logger] from the options of a command.
func New(opts Options) (*Logger, error) {
	minSeverity := SeverityInfo
	if opts.MinSeverity != "" {
		var err error
		if minSeverity, err = ParseSeverity(opts.MinSeverity); err != nil {
			return nil, err
		}
	}

	global.mx.Lock()
	quiet, output := global.quiet, global.output
	global.mx.Unlock()
	if output == nil {
		output = os.Stderr
	}

	var logger *slog.Logger
	switch {
	case opts.Quiet || quiet:
		logger = slog.New(slog.DiscardHandler)
	case opts.Colorized:
		logger = slog.New(slogcolor.NewHandler(output, colorOptions()))
	default:
		logger = slog.Default()
	}

	return &Logger{logger: logger, min: minSeverity, quiet: opts.Quiet || quiet}, nil
}

// NewLogger returns a [Logger] that logs through logger the diagnostics at or above minSeverity.
func NewLogger(logger *slog.Logger, minSeverity Severity) *Logger {
	return &Logger{logger: logger, min: minSeverity}
}

// Enabled reports whether a diagnostic of severity sev is logged: never with --quiet.
func (l *Logger) Enabled(sev Severity) bool {
	return !l.quiet && sev >= l.min
}

// Log logs msg with attrs when sev is at or above the minimum severity.
//
// Errors go to the error level, warnings to the warning level, info and hints to the info level. Each record carries
// the severity as an attribute.
func (l *Logger) Log(sev Severity, msg string, attrs ...slog.Attr) {
	if !l.Enabled(sev) {
		return
	}

	var level slog.Level
	switch sev {
	case SeverityError:
		level = slog.LevelError
	case SeverityWarning:
		level = slog.LevelWarn
	default:
		level = slog.LevelInfo
	}

	all := make([]slog.Attr, 0, len(attrs)+1)
	all = append(all, slog.String("severity", sev.String()))
	all = append(all, attrs...)
	l.logger.LogAttrs(context.Background(), level, msg, all...)
}

// colorOptions returns the slogcolor options, without the source file: every record would point at [Logger.Log].
func colorOptions() *slogcolor.Options {
	opts := *slogcolor.DefaultOptions
	opts.SrcFileMode = slogcolor.Nop

	return &opts
}

// reportedError marks an error that a command logged as a diagnostic.
type reportedError struct {
	error
}

func (e reportedError) Unwrap() error {
	return e.error
}

// Reported marks err as logged by the command, so that the root command does not print it again.
func Reported(err error) error {
	if err == nil {
		return nil
	}

	return reportedError{error: err}
}

// IsReported reports whether err, or an error it wraps, was marked with [Reported].
func IsReported(err error) bool {
	_, ok := errors.AsType[reportedError](err)

	return ok
}
