// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package custombuild

import (
	"context"
	"errors"
	"maps"
	"runtime/debug"
	"slices"
	"strings"

	"golang.org/x/mod/module"
	"golang.org/x/mod/semver"
)

const useNewSwagger = "build a new swagger instead, without --plugin"

// checkPluginSupport returns an error if the binary that info describes can't load a plugin.
func checkPluginSupport(info *debug.BuildInfo) error {
	if info == nil {
		return errors.New("this swagger has no build info, so a plugin can't match it: " + useNewSwagger)
	}
	if setting(info, "GOOS") == "windows" {
		return errors.New("go plugins are not supported on windows: " + useNewSwagger)
	}
	if setting(info, "CGO_ENABLED") != "1" {
		return errors.New("this swagger is built without cgo, as the released binaries are, and can't load a plugin: " + useNewSwagger)
	}

	return nil
}

// pluginSettings returns the flags and the environment that build a plugin like the binary that info describes.
func pluginSettings(info *debug.BuildInfo) (flags, env []string) {
	same := []string{"-tags", "-trimpath", "-race", "-msan", "-asan", "-gcflags", "-asmflags"}

	for _, s := range info.Settings {
		switch {
		case slices.Contains(same, s.Key):
			flags = append(flags, s.Key+"="+s.Value)
		case s.Key == "CGO_ENABLED", strings.HasPrefix(s.Key, "GO"): // GOOS, GOARCH, GOAMD64, GOEXPERIMENT...
			env = append(env, s.Key+"="+s.Value)
		}
	}

	// a toolchain built from source has a version such as "devel go1.28-0a1b2c3", which go can't download
	if toolchain, _, _ := strings.Cut(info.GoVersion, " "); strings.HasPrefix(toolchain, "go") {
		env = append(env, "GOTOOLCHAIN="+toolchain)
	}

	return flags, env
}

// newerVersions returns the versions in the module graph of dir that are newer than the pinned ones.
//
// Go selects the highest version that a module requires, and ignores a requirement on a version that the main module excludes.
// A replace directive would select the right code, but -trimpath writes the version before the replacement in the binary, so
// the package would differ from the one of the running swagger.
func newerVersions(ctx context.Context, dir string, env []string, pinned []*debug.Module) ([]module.Version, error) {
	out, err := runGo(ctx, dir, env, "mod", "graph")
	if err != nil {
		return nil, err
	}

	versions := make(map[string]string, len(pinned))
	for _, dep := range pinned {
		versions[dep.Path] = dep.Version
	}

	newer := make(map[module.Version]struct{})
	for node := range strings.FieldsSeq(string(out)) {
		path, version, _ := strings.Cut(node, "@")
		if want, ok := versions[path]; ok && semver.Compare(version, want) > 0 {
			newer[module.Version{Path: path, Version: version}] = struct{}{}
		}
	}

	return slices.Collect(maps.Keys(newer)), nil
}

func setting(info *debug.BuildInfo, key string) string {
	for _, s := range info.Settings {
		if s.Key == key {
			return s.Value
		}
	}

	return ""
}
