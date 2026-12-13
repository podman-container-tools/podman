// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package golang

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/go-openapi/inflect"
)

// asJSON marshals data to a compact JSON string.
func asJSON(data any) (string, error) {
	b, err := json.Marshal(data)
	if err != nil {
		return "", err
	}

	return string(b), nil
}

// asPrettyJSON marshals data to an indented JSON string.
func asPrettyJSON(data any) (string, error) {
	b, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return "", err
	}

	return string(b), nil
}

func pluralizeFirstWord(arg string) string {
	sentence := strings.Split(arg, " ")
	if len(sentence) == 1 {
		return inflect.Pluralize(arg)
	}

	return inflect.Pluralize(sentence[0]) + " " + strings.Join(sentence[1:], " ")
}

// split splits a string around each instance of sep, and returns the parts in a map keyed "_0", "_1", ...
//
// It works like split from sprig, so a template written for sprig keeps working:
//
//	{{ (split "." "pkg.Type")._0 }} renders "pkg"
func split(sep, str string) map[string]string {
	parts := strings.Split(str, sep)
	res := make(map[string]string, len(parts))

	for i, part := range parts {
		res["_"+strconv.Itoa(i)] = part
	}

	return res
}

var foldReplacer = strings.NewReplacer("\n", " ", "\r", "")

// fold joins the lines of in into one: a line feed becomes a space and a carriage return is dropped.
func fold(in string) string {
	return foldReplacer.Replace(in)
}

var mdNewLineReplacer = strings.NewReplacer("\r\n", "</br>", "\n", "</br>", "\r", "</br>")

// markdownBlock trims in and replaces each line break with "</br>", so a multi-line text fits in a markdown table cell.
func markdownBlock(in string) string {
	return mdNewLineReplacer.Replace(strings.TrimSpace(in))
}
