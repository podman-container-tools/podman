// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package genapp

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"

	"golang.org/x/mod/modfile"
)

// goModFile is "go.mod". The go command reads a module definition from a file of that name.
const goModFile = "go.mod"

// InitModule writes a go.mod in dir, as "go mod init" would.
//
// It writes the module path, the go directive, the toolchain directive when [WithToolchain] asks
// for one, and the requirements declared with [WithRequire], formatted the way the go command
// formats a go.mod. It runs no command and reads no environment, so a generator can lay down a
// buildable module on a machine with no Go toolchain installed, and the file it produces does not
// depend on the one that is installed.
//
// InitModule resolves nothing, and neither does "go mod init". Versions come from "go mod tidy",
// which needs the toolchain and the network. Declare what the templates import with [WithRequire]
// to give tidy versions to start from.
//
// InitModule creates dir if needed. A go.mod already in dir is left alone and reported as
// [fs.ErrExist], unless [WithReplaceExisting] is set. The write goes through an [os.Root] opened on
// dir, so a symbolic link at go.mod is never followed.
//
// InitModule needs no [GoGenApp]. Use [GoGenApp.InitModule] to write into the app's output path,
// confined by [WithRoot].
func InitModule(dir string, opts ...ModOption) error {
	return initModule("", dir, defaultModes(), opts)
}

// InitModule writes a go.mod in the output path, as the package function [InitModule] does in a
// directory.
//
// The write is confined by [WithRoot] when it is set, like every write of a [GoGenApp].
func (g *GoGenApp) InitModule(opts ...ModOption) error {
	return initModule(g.root, g.outputPath, g.modes, opts)
}

// initModule writes the go.mod in output, confined to rootDir. See [openRoot].
func initModule(rootDir, output string, created modes, opts []ModOption) error {
	o, err := applyModWithDefaults(opts)
	if err != nil {
		return err
	}

	content, err := buildModFile(o)
	if err != nil {
		return err
	}

	root, down, err := openRoot(rootDir, output, created.dir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()

	written := destination{
		root:      root,
		rel:       filepath.Join(down, goModFile),
		target:    filepath.Join(output, goModFile),
		displayed: filepath.Join(output, goModFile),
	}

	if err := checkModuleAbsent(written, o); err != nil {
		return err
	}

	if down != "." {
		if err := root.MkdirAll(down, created.dir); err != nil {
			return fmt.Errorf("cannot create the module directory %q: %w: %w", output, err, ErrGenApp)
		}
	}

	return writeModFile(written, content, created.file)
}

// EditModule changes the go.mod in dir, as "go mod edit" would.
//
// It applies only the options passed: [WithRequire] adds a requirement or sets its version,
// [WithReplace] adds a replace directive, and [WithModulePath], [WithGoVersion] and [WithToolchain]
// change their directive. Everything else in the file stays. It runs no command:
//
//	err := genapp.EditModule("./gen",
//		genapp.WithRequire("github.com/go-openapi/strfmt", "v0.24.0", false),
//		genapp.WithReplace("example.com/models", "../models", ""),
//	)
//
// dir must hold a go.mod: EditModule creates nothing, and returns [fs.ErrNotExist] when it is missing.
// The file is written back through a temporary file and renamed, as [InitModule] writes it, with the
// mode of a new file.
//
// EditModule needs no [GoGenApp]. Use [GoGenApp.EditModule] to edit the go.mod in the app's output
// path, confined by [WithRoot].
func EditModule(dir string, opts ...ModOption) error {
	return editModule("", dir, defaultModes(), opts)
}

// EditModule changes the go.mod in the output path, as the package function [EditModule] does in a
// directory.
func (g *GoGenApp) EditModule(opts ...ModOption) error {
	return editModule(g.root, g.outputPath, g.modes, opts)
}

// editModule edits the go.mod in output, confined to rootDir. See [openRoot].
func editModule(rootDir, output string, created modes, opts []ModOption) error {
	o := applyModOptions(modOptions{}, opts)
	if err := o.check(); err != nil {
		return err
	}

	if output == "" {
		output = "."
	}

	// checked before openRoot, which creates a missing output path
	if err := checkModulePresent(output); err != nil {
		return err
	}

	root, down, err := openRoot(rootDir, output, created.dir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()

	edited := destination{
		root:      root,
		rel:       filepath.Join(down, goModFile),
		target:    filepath.Join(output, goModFile),
		displayed: filepath.Join(output, goModFile),
	}

	content, err := root.ReadFile(edited.rel)
	if err != nil {
		return fmt.Errorf("cannot read %q: %w: %w", edited.displayed, err, ErrGenApp)
	}

	file, err := modfile.Parse(edited.displayed, content, nil)
	if err != nil {
		return fmt.Errorf("cannot parse %q: %w: %w", edited.displayed, err, ErrGenApp)
	}

	if err := applyEdits(file, o); err != nil {
		return fmt.Errorf("cannot edit %q: %w", edited.displayed, err)
	}

	file.Cleanup()

	return writeModFile(edited, modfile.Format(file.Syntax), created.file)
}

// applyEdits applies to file the directives set in o.
func applyEdits(file *modfile.File, o modOptions) error {
	if o.modulePath != "" {
		if err := file.AddModuleStmt(o.modulePath); err != nil {
			return fmt.Errorf("cannot declare module %q: %w: %w", o.modulePath, err, ErrGenApp)
		}
	}

	if o.goVersion != "" {
		if err := file.AddGoStmt(o.goVersion); err != nil {
			return fmt.Errorf("cannot declare go %q: %w: %w", o.goVersion, err, ErrGenApp)
		}
	}

	if o.toolchain != "" {
		if err := file.AddToolchainStmt(o.toolchain); err != nil {
			return fmt.Errorf("cannot declare toolchain %q: %w: %w", o.toolchain, err, ErrGenApp)
		}
	}

	for _, required := range o.requires {
		if err := file.AddRequire(required.path, required.version); err != nil {
			return fmt.Errorf("cannot require %q %q: %w: %w", required.path, required.version, err, ErrGenApp)
		}
	}

	markIndirect(file, o.requires)

	return addReplaces(file, o.replaces)
}

// writeModFile writes a go.mod through a temporary file, then renames.
//
// It writes through a temporary file and renames, as [GoGenApp.RenderFile] does, so a go.mod
// appears whole or not at all, and a symbolic link standing at the path is removed rather than
// written through.
func writeModFile(d destination, content []byte, mode fs.FileMode) (err error) {
	temporary, temporaryRel, err := createTemp(d.root, d.dir(), goModFile, mode)
	if err != nil {
		return fmt.Errorf("cannot create a temporary file for %q: %w: %w", d.target, err, ErrGenApp)
	}

	defer func() {
		if err == nil {
			return
		}

		_ = temporary.Close()
		_ = d.root.Remove(temporaryRel)
	}()

	if _, err = temporary.Write(content); err != nil {
		return fmt.Errorf("cannot write %q: %w: %w", d.target, err, ErrGenApp)
	}

	if err = temporary.Close(); err != nil {
		return fmt.Errorf("cannot close %q: %w: %w", d.target, err, ErrGenApp)
	}

	return commit(d, temporaryRel)
}

// checkModuleAbsent reports an existing go.mod, unless the caller asked to replace it.
//
// It reads the entry with [os.Root.Lstat] rather than Stat, so a symbolic link at the path counts
// as something already there. Stat follows the link and calls a dangling one absent, and InitModule
// would then write over a link the caller never put there.
func checkModuleAbsent(d destination, o modOptions) error {
	if o.replace {
		return nil
	}

	switch _, err := d.root.Lstat(d.rel); {
	case err == nil:
		return fmt.Errorf("%q exists, see WithReplaceExisting: %w: %w", d.target, fs.ErrExist, ErrGenApp)
	case errors.Is(err, fs.ErrNotExist):
		return nil
	default:
		return fmt.Errorf("cannot read %q: %w: %w", d.target, err, ErrGenApp)
	}
}

// buildModFile renders the go.mod content.
func buildModFile(o modOptions) ([]byte, error) {
	file := new(modfile.File)

	if err := file.AddModuleStmt(o.modulePath); err != nil {
		return nil, fmt.Errorf("cannot declare module %q: %w: %w", o.modulePath, err, ErrGenApp)
	}

	if err := file.AddGoStmt(o.goVersion); err != nil {
		return nil, fmt.Errorf("cannot declare go %q: %w: %w", o.goVersion, err, ErrGenApp)
	}

	if o.toolchain != "" {
		if err := file.AddToolchainStmt(o.toolchain); err != nil {
			return nil, fmt.Errorf("cannot declare toolchain %q: %w: %w", o.toolchain, err, ErrGenApp)
		}
	}

	for _, required := range o.requires {
		if err := file.AddRequire(required.path, required.version); err != nil {
			return nil, fmt.Errorf(
				"cannot require %q %q: %w: %w", required.path, required.version, err, ErrGenApp,
			)
		}
	}

	markIndirect(file, o.requires)

	if err := addReplaces(file, o.replaces); err != nil {
		return nil, err
	}

	file.Cleanup()

	return modfile.Format(file.Syntax), nil
}

// addReplaces adds the replace directives declared with [WithReplace].
func addReplaces(file *modfile.File, replaces []replacement) error {
	for _, replaced := range replaces {
		if err := file.AddReplace(replaced.oldPath, "", replaced.newPath, replaced.newVersion); err != nil {
			return fmt.Errorf("cannot replace %q with %q: %w: %w", replaced.oldPath, replaced.newPath, err, ErrGenApp)
		}
	}

	return nil
}

// markIndirect sets the "// indirect" comment of each requirement declared with [WithRequire] to
// what the caller declared, and leaves the other requirements alone.
//
// modfile carries the flag on the parsed rule rather than taking it when a requirement is added, so
// the requirements are matched back by path.
func markIndirect(file *modfile.File, declared []requirement) {
	if len(declared) == 0 {
		return
	}

	indirect := make(map[string]bool, len(declared))
	for _, required := range declared {
		indirect[required.path] = required.indirect
	}

	for _, required := range file.Require {
		if marked, ok := indirect[required.Mod.Path]; ok {
			required.Indirect = marked
		}
	}

	file.SetRequire(file.Require)
}
