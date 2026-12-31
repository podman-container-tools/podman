// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package generator

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/viper"
)

// LanguageDefinition in the configuration file.
//
// Its Layout is applied as a set of overrides on top of the default render plan
// during [GenOpts.Prepare] (see resolveSections).
type LanguageDefinition struct {
	Layout     SectionOpts    `mapstructure:"layout"`
	Formatting FormattingOpts `mapstructure:"formatting"`
	Naming     NamingOpts     `mapstructure:"naming"`
	Templates  TemplatesOpts  `mapstructure:"templates"`
	Markdown   MarkdownOpts   `mapstructure:"markdown"`
	Formats    []FormatOpts   `mapstructure:"formats"`
}

// MarkdownOpts configures generate markdown.
//
// In a configuration file:
//
//	markdown:
//	  anchors: attributes
type MarkdownOpts struct {
	// Anchors sets how link targets are declared: "github" (the default) or "attributes".
	// The --markdown-anchors flag wins over it.
	Anchors string `mapstructure:"anchors"`
}

// NamingOpts configures how names from the spec become go identifiers and file names.
//
// In a configuration file:
//
//	naming:
//	  legacy: true
//	  title_case_caps_runs: true
type NamingOpts struct {
	// Legacy names things as go-swagger did up to v0.36, with github.com/go-openapi/swag/mangling.
	Legacy bool `mapstructure:"legacy"`

	// TitleCaseCapsRuns title-cases a word written in upper case that is not a known initialism: "ACMEChallengeType"
	// gives AcmeChallengeType. It has no effect with Legacy.
	TitleCaseCapsRuns bool `mapstructure:"title_case_caps_runs"`
}

// TemplatesOpts configures the functions the templates may call.
//
// In a configuration file:
//
//	templates:
//	  sprig: true
type TemplatesOpts struct {
	// Sprig adds the functions of github.com/Masterminds/sprig/v3. A go-swagger function of the same name wins.
	Sprig bool `mapstructure:"sprig"`
}

// FormattingOpts configures how the generated go code is formatted.
//
// In a configuration file:
//
//	formatting:
//	  gofumpt:
//	    enabled: true
//	    lang_version: go1.25
//	    extra_rules: [group_params]
type FormattingOpts struct {
	GoFumpt GoFumptOpts `mapstructure:"gofumpt"`
}

// GoFumptOpts applies the rules of gofumpt (mvdan.cc/gofumpt) on top of gofmt.
type GoFumptOpts struct {
	Enabled bool `mapstructure:"enabled"`

	// LangVersion is the go version the generated code targets, as in "go1.25". gofumpt holds back
	// the rules that need a newer language. Empty means go1, which holds back all of them.
	LangVersion string `mapstructure:"lang_version"`

	// ExtraRules turns on rules gofumpt leaves off, as named by its -extra flag: "group_params",
	// "clothe_returns", "balance_calls".
	ExtraRules []string `mapstructure:"extra_rules"`
}

// DefaultConfig returns the settings a configuration file may hold, at their default values,
// keyed as [ReadConfig] reads them.
//
// It leaves out the `layout:` section. A layout replaces the sections it names for every generate command,
// so no single default fits: a server layout applied to "generate client" would render server templates.
func DefaultConfig() map[string]any {
	return map[string]any{
		"formatting": map[string]any{
			"gofumpt": map[string]any{
				"enabled":      false,
				"lang_version": "",
				"extra_rules":  []string{},
			},
		},
		"naming": map[string]any{
			"legacy":               false,
			"title_case_caps_runs": false,
		},
		"templates": map[string]any{
			"sprig": false,
		},
		"markdown": map[string]any{
			"anchors": "",
		},
		"formats": []any{},
	}
}

// LanguageConfig structure that is obtained from parsing a config file.
type LanguageConfig map[string]LanguageDefinition

// ReadConfig at the specified path, when no path is specified it will look into
// the current directory and load a .swagger.{yml,json,hcl,toml,properties} file
// Returns a viper config or an error.
func ReadConfig(fpath string) (*viper.Viper, error) {
	v := viper.New()
	if fpath != "" {
		if !fileExists(fpath, "") {
			return nil, fmt.Errorf("can't find file for %q", fpath)
		}
		file, err := os.Open(fpath)
		if err != nil {
			return nil, err
		}
		defer func() { _ = file.Close() }()
		ext := filepath.Ext(fpath)
		if len(ext) > 0 {
			ext = ext[1:]
		}
		v.SetConfigType(ext)
		if err := v.ReadConfig(file); err != nil {
			return nil, err
		}
		return v, nil
	}

	v.SetConfigName(".swagger")
	v.AddConfigPath(".")
	if err := v.ReadInConfig(); err != nil {
		var e viper.UnsupportedConfigError
		if !errors.As(err, &e) && v.ConfigFileUsed() != "" {
			return nil, err
		}
	}
	return v, nil
}
