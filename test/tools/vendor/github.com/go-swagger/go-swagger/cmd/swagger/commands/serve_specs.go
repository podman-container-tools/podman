// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package commands

import (
	"encoding/json"
	"fmt"
	"net/url"
	"path"
	"path/filepath"
	"strings"

	"github.com/go-openapi/runtime/server-middleware/docui"
)

const (
	defaultSpecDoc  = "swagger.json"
	defaultSpecsDir = "specs"
)

// servedSpec is a spec to serve, as a JSON document.
type servedSpec struct {
	source string // the argument of the command: a file or a URL
	doc    []byte
}

// info returns the title and the version of the spec. Both are empty when the spec has no info section.
func (s servedSpec) info() (title, version string) {
	var doc struct {
		Info struct {
			Title   string `json:"title"`
			Version string `json:"version"`
		} `json:"info"`
	}
	if err := json.Unmarshal(s.doc, &doc); err != nil {
		return "", ""
	}

	return strings.TrimSpace(doc.Info.Title), strings.TrimSpace(doc.Info.Version)
}

// fileName returns the last element of the source, without its folder or the query of a URL.
func (s servedSpec) fileName() string {
	if _, local := localFile(s.source); !local {
		if u, err := url.Parse(s.source); err == nil {
			return path.Base(u.Path)
		}
	}

	return filepath.Base(s.source)
}

// specPaths returns the path to serve each spec at, under basePath.
//
// The first spec is served at swagger.json, and the others at specs/{file name}.json. When several files have the same
// name, the next ones get a number, such as specs/pets-2.json.
//
// The path comes from the file name and not from the title, so it does not change when --watch reloads the spec.
func specPaths(basePath string, specs []servedSpec) []string {
	stems := make([]string, len(specs))
	taken := make(map[string]bool, len(specs))
	for i, spec := range specs {
		name := spec.fileName()
		stems[i] = strings.TrimSuffix(name, path.Ext(name))
		if stems[i] == "" || stems[i] == "/" {
			stems[i] = "spec"
		}
	}

	// a numbered name must not take the name of another file
	reserved := make(map[string]bool, len(specs))
	for _, stem := range stems {
		reserved[stem] = true
	}

	paths := make([]string, len(specs))
	for i, stem := range stems {
		if i == 0 {
			paths[i] = path.Join(basePath, defaultSpecDoc)

			continue
		}

		unique := stem
		for n := 2; taken[unique] || (unique != stem && reserved[unique]); n++ {
			unique = fmt.Sprintf("%s-%d", stem, n)
		}
		taken[unique] = true
		paths[i] = path.Join(basePath, defaultSpecsDir, unique+".json")
	}

	return paths
}

// specURLs returns the name and the URL of each spec, for the selector of the doc UI.
//
// The name is the title and the version of the spec. When several specs have the same, the file name is added.
// A spec without a title and a version has the name of its file.
func specURLs(specs []servedSpec, paths []string) []docui.NamedSpecURL {
	urls := make([]docui.NamedSpecURL, len(specs))
	count := make(map[string]int, len(specs))
	for i, spec := range specs {
		title, version := spec.info()
		name := strings.TrimSpace(title + " " + version)
		if name == "" {
			name = spec.fileName()
		}
		count[name]++
		urls[i] = docui.NamedSpecURL{
			Name: name,
			URL:  (&url.URL{Path: paths[i]}).String(),
		}
	}

	for i, spec := range specs {
		if name := urls[i].Name; count[name] > 1 {
			urls[i].Name = fmt.Sprintf("%s (%s)", name, spec.fileName())
		}
	}

	return urls
}
