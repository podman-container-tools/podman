// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

//go:build windows

package commands

// validatePlugin exposes no option on windows: go plugins are not supported there.
type validatePlugin struct{}

func (validatePlugin) pluginPath() string {
	return ""
}
