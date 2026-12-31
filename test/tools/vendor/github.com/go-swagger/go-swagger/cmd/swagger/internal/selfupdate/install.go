// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package selfupdate

import (
	"path/filepath"
	"strings"
)

// Install is the way the running binary was installed, as far as its path tells.
type Install int

const (
	// InstallFile is a binary that self-update may replace: a release binary, or a build by go install or from source.
	InstallFile Install = iota
	// InstallPackage is a binary installed by a deb, rpm or apk package, or shipped in the docker image.
	InstallPackage
	// InstallHomebrew is a binary installed by Homebrew.
	InstallHomebrew
)

// packagedPath is the path of the binary in the deb, rpm and apk packages (nfpm bindir) and in the docker image.
const packagedPath = "/usr/bin/swagger"

// Classify returns how the binary exe was installed. exe must have its symbolic links resolved.
func Classify(exe string) Install {
	slashed := filepath.ToSlash(exe)
	switch {
	case slashed == packagedPath:
		return InstallPackage
	case strings.Contains(slashed, "/Cellar/"):
		return InstallHomebrew
	default:
		return InstallFile
	}
}

// Hint tells how to upgrade a binary installed with in. It is empty for [InstallFile].
func (in Install) Hint() string {
	switch in {
	case InstallPackage:
		return "this binary belongs to a system package or a docker image: upgrade the package or pull the latest image"
	case InstallHomebrew:
		return "this binary was installed by Homebrew: upgrade it with brew"
	default:
		return ""
	}
}
