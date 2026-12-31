// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package genapp

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// gopathPackage returns the import path the output path has under GOPATH.
//
// A tree under GOPATH/src builds without a go.mod when GO111MODULE is off, and the way down from
// src is its import path. Modules came later and win where both apply, so this is reached only
// after the walk for a go.mod has found none.
//
// GOPATH comes from the environment and the target from the caller, so the two may reach one
// directory through different symbolic links. Each entry of GOPATH is tried four times, in the
// order the go command's search.InDir uses: both paths as written, the target resolved, src
// resolved, then both resolved. A path that does not resolve, such as a target not created yet,
// takes part as written only.
func gopathPackage(target string) (string, bool) {
	targets := withResolved(target)

	for _, entry := range filepath.SplitList(goPath()) {
		if entry == "" {
			continue
		}

		srcs := withResolved(filepath.Join(entry, "src"))

		for _, src := range srcs {
			for _, candidate := range targets {
				if within, ok := descendantOf(src, candidate); ok {
					return filepath.ToSlash(within), true
				}
			}
		}
	}

	return "", false
}

// withResolved returns pth, followed by pth with its symbolic links resolved when that differs and
// resolves at all.
func withResolved(pth string) []string {
	resolved, err := filepath.EvalSymlinks(pth)
	if err != nil || resolved == pth {
		return []string{pth}
	}

	return []string{pth, resolved}
}

// goPath returns GOPATH, or the directory the go command falls back to when it is unset.
func goPath() string {
	if fromEnv := os.Getenv("GOPATH"); fromEnv != "" {
		return fromEnv
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}

	return filepath.Join(home, "go")
}

// descendantOf reports whether target sits below parent, and the way down to it.
//
// [filepath.Rel] does the comparing, which is what separates this from a prefix test: it reads ".."
// and "." rather than matching text, and it reports an error where no relative path exists at all —
// a GOPATH on one Windows volume and an output path on another. Such an entry is one this target
// does not belong to, not a failure.
//
// The way down is cut from the target rather than taken from Rel, so a case-insensitive match on
// Windows still yields the import path with the case the directories actually have.
func descendantOf(parent, target string) (string, bool) {
	parent, target = filepath.Clean(parent), filepath.Clean(target)

	comparedParent, comparedTarget := parent, target
	if runtime.GOOS == "windows" {
		comparedParent, comparedTarget = strings.ToLower(parent), strings.ToLower(target)
	}

	within, err := filepath.Rel(comparedParent, comparedTarget)
	if err != nil {
		return "", false
	}

	if within == "." || within == ".." || strings.HasPrefix(within, ".."+string(filepath.Separator)) {
		return "", false
	}

	return target[len(parent)+1:], true
}
