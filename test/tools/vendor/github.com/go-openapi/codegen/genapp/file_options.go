// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package genapp

type (
	// FileOption configures one call to [GoGenApp.Render], [GoGenApp.RenderFile] or
	// [GoGenApp.RenderBytes].
	//
	// The options given to [New] hold for every file. A FileOption holds for the file it is passed
	// with, for a generator whose settings differ from one template to the next.
	FileOption func(fileOptions) fileOptions

	fileOptions struct {
		unformatted  bool
		keepExisting bool
	}
)

// Unformatted(true) writes this file as the template rendered it.
//
// It skips formatting whatever the target's name, as [WithSkipFormat] does for every file. It only
// ever skips: a target that [WithSkipFormat] or [WithSkipFormatFunc] leaves unformatted stays so.
// No imports reporter runs for the file. [GoGenApp.Render] honours it too.
//
// Use it when the generator decides per template, as go-swagger does with the skip_format key of a
// template's settings:
//
//	err := app.RenderFile(target, template.Name, data, genapp.Unformatted(template.SkipFormat))
//
// Unformatted(false) changes nothing. When several Unformatted options are passed, the last one
// applies.
func Unformatted(skip bool) FileOption {
	return func(o fileOptions) fileOptions {
		o.unformatted = skip

		return o
	}
}

// KeepExisting(true) leaves the target alone when something is already there, and returns
// [ErrKept]. KeepExisting(false) changes nothing. When several KeepExisting options are passed,
// the last one applies.
//
// Use it for a file written once and then edited by hand, such as the configure_<name>.go that
// go-swagger generates for a server. The check runs before the template does, so a kept file costs
// no render.
//
// [GoGenApp.RenderFile] checks again when it commits the file: it links the new file to the target
// name, and a link fails on a name that exists. A file that appears between the check and the
// write is kept too. On a file system without hard links, RenderFile checks once more and renames,
// which leaves a short race.
//
// [GoGenApp.RenderBytes] runs the same check against the output path, and writes nothing either
// way. Anything at the target counts: a file, a directory or a symbolic link, dangling or not.
func KeepExisting(keep bool) FileOption {
	return func(o fileOptions) fileOptions {
		o.keepExisting = keep

		return o
	}
}

// applyFileOptions folds the chain over the zero options, left to right.
func applyFileOptions(opts []FileOption) fileOptions {
	var o fileOptions

	for _, apply := range opts {
		if apply != nil {
			o = apply(o)
		}
	}

	return o
}
