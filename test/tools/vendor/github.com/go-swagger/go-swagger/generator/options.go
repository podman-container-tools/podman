// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package generator

import (
	"text/template"

	"github.com/spf13/viper"

	"github.com/go-openapi/analysis"
	templatesrepo "github.com/go-openapi/codegen/templates-repo"
	"github.com/go-swagger/go-swagger/generator/internal/funcmaps"
	"github.com/go-swagger/go-swagger/generator/internal/language"
)

// Option configures a [GenOpts] when building it with [NewGenOpts].
//
// The option surface is intentionally small: presets ([ForServer], [ForClient], ...) plus a few ubiquitous setters.
//
// Anything else is set directly on the exported [GenOpts] fields before the options are finalized by [GenOpts.Prepare].
type Option func(*GenOpts)

// GenOpts encapsulates the generator options.
type GenOpts struct {
	IncludeModel               bool
	IncludeValidator           bool
	IncludeHandler             bool
	IncludeParameters          bool
	IncludeResponses           bool
	IncludeURLBuilder          bool
	IncludeMain                bool
	IncludeSupport             bool
	IncludeCLI                 bool
	ExcludeSpec                bool
	DumpData                   bool
	ValidateSpec               bool
	FlattenOpts                *analysis.FlattenOpts
	IsClient                   bool
	IsMarkdown                 bool
	IsMarkdownSite             bool               // several markdown pages, for Hugo: IsMarkdown is set too
	machineryBuilt             bool               // guards buildMachinery (language opts, func map)
	sectionsResolved           bool               // guards resolveSections (default render plan)
	config                     LanguageDefinition // the configuration file, read once by readConfig
	specNormalized             bool               // guards normalize (spec path resolution)
	targetEnsured              bool               // guards ensureTarget (target directory checks)
	prepared                   bool               // guards Prepare
	diagnostics                *diagnostics       // wraps OnDiagnostic, see Prepare
	PropertiesSpecOrder        bool
	StrictAdditionalProperties bool
	WithGoRunGoGenerate        bool
	NoDefaultOmitEmpty         bool

	Spec                   string
	APIPackage             string
	ModelPackage           string
	ServerPackage          string
	ClientPackage          string
	CliPackage             string
	CliAppName             string // name of cli app. For example "dockerctl"
	ImplementationPackage  string
	WithAuthContext        bool // the configure file uses the auth functions that get the request context: KeyAuthCtx, not KeyAuth
	WithAuth               bool // server: generate auth_{name}.go, with one simple authentication function for each scheme. Excludes WithAuthContext. Client: generate {name}_auth.go, which sends the credentials each operation requires
	WithAuthRequest        bool // the API has auth functions that get the request: KeyAuthRequest. Excludes WithAuthContext
	Principal              string
	PrincipalCustomIface   bool   // user-provided interface for Principal (non-nullable)
	Target                 string // dir location where generated code is written to
	Sections               SectionOpts
	LanguageOpts           *language.Options
	TypeMapping            map[string]string
	Imports                map[string]string
	DefaultScheme          string
	DefaultProduces        string
	DefaultConsumes        string
	WithXML                bool
	TemplateDir            string
	Template               string // use registered contrib template
	TemplatePlugin         string // TemplatePlugin names an optional Go plugin contributing template functions (not available on windows).
	RegenerateConfigureAPI bool
	Operations             []string
	Models                 []string
	Tags                   []string
	StructTags             []string
	Name                   string
	FlagStrategy           string
	CompatibilityMode      string
	ExistingModels         string
	Copyright              string
	SkipTagPackages        bool
	MainPackage            string
	IgnoreOperations       bool
	AllowEnumCI            bool
	StrictResponders       bool
	AcceptDefinitionsOnly  bool
	WantsRootedErrorPath   bool
	WantsStringer          bool
	WantsGetters           bool // generate a Get<Field> method for each field on models (--generate-getters)
	ValidationConstants    bool // generate exported constants for validation parameters (--validation-constants)
	ReturnErrors           bool
	WithExtraInitialisms   []string
	Restricted             bool
	Rooted                 string
	AllowDuplicateKeys     bool // accept a YAML mapping that repeats a key, and keep the first value (--allow-duplicate-keys)
	YAML11                 bool // read YAML specs as YAML 1.1 instead of YAML 1.2 (--yaml11)
	EnsureTarget           bool // create the target directory when it does not exist

	// InitModule writes a go.mod in the target directory when no module encloses it (--init-module).
	// The go.mod declares [GenOpts.ModulePath] and requires nothing.
	InitModule bool

	// ModulePath names the module that [GenOpts.InitModule] declares (--module-path).
	// It defaults to the name of the target directory.
	ModulePath     string
	MarkdownOutput string

	// MarkdownAnchors sets how generate markdown declares link targets (--markdown-anchors, or
	// `markdown: {anchors: ...}`): [MarkdownAnchorsGitHub], the default, or [MarkdownAnchorsAttributes], the default of
	// [ForMarkdownSite].
	MarkdownAnchors string

	// VerifyFile receives each generated file in place of writing it to disk.
	// When Parallel is greater than 1, calls may run concurrently.
	VerifyFile func(path string, content []byte) `json:"-" yaml:"-"`

	// Formatting configures how the generated go code is formatted.
	// A `formatting:` section of the configuration file replaces it during Prepare.
	Formatting FormattingOpts

	// LegacyNaming names things as go-swagger did up to v0.36 (--legacy-naming, or `naming: {legacy: true}`).
	LegacyNaming bool

	// TitleCaseCapsRuns title-cases a word written in upper case that is not a known initialism, so a definition
	// named "ACMEChallengeType" gives the type AcmeChallengeType instead of ACMEChallengeType
	// (--title-case-caps-runs, or `naming: {title_case_caps_runs: true}`). It has no effect with LegacyNaming.
	TitleCaseCapsRuns bool

	// WithSprig adds the sprig functions to the templates (--with-sprig, or `templates: {sprig: true}`).
	WithSprig bool
	Parallel  int

	// Viper carries an optional configuration (typically a `.swagger.{yml,json}` file).
	// Its `layout:` sections are applied as overrides on top of the default render plan during Prepare,
	// its `formatting:` section replaces [GenOpts.Formatting], and its `naming:` and `templates:` sections may turn
	// on [GenOpts.LegacyNaming], [GenOpts.TitleCaseCapsRuns] and [GenOpts.WithSprig].
	Viper *viper.Viper

	// OnDiagnostic receives the diagnostics of the generator: warnings about the spec, the summary of a run.
	// The generator calls it from one goroutine at a time. When nil, diagnostics are dropped.
	OnDiagnostic func(Diagnostic) `json:"-"`

	templates   *templatesrepo.Repository
	site        *site // the pages of generate markdown site, see pageRef
	funcMap     template.FuncMap
	novalidate  bool
	skipImports bool
}

// NewGenOpts builds a [GenOpts] and applies the given options.
//
// It doesnt't perform any I/O and neither does it build any derived state.
// I/O and state building occur in [GenOpts.Prepare], called by the Generate* entry points.
//
// A typical caller selects a preset, sets the spec and target, tweaks any exported fields it needs
// then hands the result to a Generate* function, like so:
//
//	opts := generator.NewGenOpts(
//		generator.ForServer(),
//		generator.WithSpec("swagger.yml"),
//		generator.WithTarget("./gen"),
//	)
//	err := generator.GenerateServer("MyAPI", models, operations, opts)
func NewGenOpts(opts ...Option) *GenOpts {
	g := &GenOpts{}
	for _, apply := range opts {
		apply(g)
	}

	return g
}

// WithDiagnostics sets the callback that receives the diagnostics of the generator.
//
// The generator calls it from one goroutine at a time.
func WithDiagnostics(onDiagnostic func(Diagnostic)) Option {
	return func(g *GenOpts) { g.OnDiagnostic = onDiagnostic }
}

// WithSpec sets the source spec location (a file path or an http[s] URL).
func WithSpec(spec string) Option {
	return func(g *GenOpts) { g.Spec = spec }
}

// WithTarget sets the directory where generated code is written.
func WithTarget(target string) Option {
	return func(g *GenOpts) { g.Target = target }
}

// Values of [GenOpts.MarkdownAnchors].
const (
	// MarkdownAnchorsGitHub declares no ids: links point at the ids renderers derive from the heading text, as GitHub,
	// GitLab and Hugo do. Headings of link targets hold a label and a go name, such as "Model: Pet".
	MarkdownAnchorsGitHub = funcmaps.MarkdownAnchorsGitHub

	// MarkdownAnchorsAttributes declares ids with heading attributes, such as "### Pet {#pet}", for Hugo, Pandoc,
	// kramdown and MkDocs (attr_list).
	MarkdownAnchorsAttributes = funcmaps.MarkdownAnchorsAttributes
)

// WithMarkdownAnchors sets how generate markdown declares link targets: [MarkdownAnchorsGitHub] or
// [MarkdownAnchorsAttributes].
func WithMarkdownAnchors(anchors string) Option {
	return func(g *GenOpts) { g.MarkdownAnchors = anchors }
}

// WithViper sets an optional configuration whose `layout:` sections override the
// default render plan during [GenOpts.Prepare].
func WithViper(cfg *viper.Viper) Option {
	return func(g *GenOpts) { g.Viper = cfg }
}

// WithTemplatePlugin sets a Go plugin providing extra template functions.
//
// Go plugins are not supported on Windows, where the option is ignored.
func WithTemplatePlugin(pluginPath string) Option {
	return func(g *GenOpts) { g.TemplatePlugin = pluginPath }
}

// applyStandardLayout sets the conventional package names shared by the presets.
func applyStandardLayout(g *GenOpts) {
	g.APIPackage = defaultOperationsTarget
	g.ModelPackage = defaultModelsTarget
	g.ServerPackage = defaultServerTarget
	g.ClientPackage = defaultClientTarget
}

// ForServer configures the options to generate a server: models, validators,
// handlers, parameters, responses and the supporting files.
func ForServer() Option {
	return func(g *GenOpts) {
		applyStandardLayout(g)
		g.IsClient = false
		g.IncludeModel = true
		g.IncludeValidator = true
		g.IncludeHandler = true
		g.IncludeParameters = true
		g.IncludeResponses = true
		g.IncludeURLBuilder = true
		g.IncludeSupport = true
	}
}

// ForClient configures the options to generate a client.
func ForClient() Option {
	return func(g *GenOpts) {
		applyStandardLayout(g)
		g.IsClient = true
		g.IncludeModel = true
		g.IncludeHandler = true
		g.IncludeParameters = true
		g.IncludeResponses = true
		g.IncludeSupport = true
	}
}

// ForModel configures the options to generate models only.
func ForModel() Option {
	return func(g *GenOpts) {
		applyStandardLayout(g)
		g.IncludeModel = true
		g.IsClient = false
		g.IsMarkdown = false
	}
}

// ForCli configures the options to generate a command-line client.
func ForCli() Option {
	return func(g *GenOpts) {
		applyStandardLayout(g)
		g.IsClient = true
		g.IncludeCLI = true
		g.IsMarkdown = false
		g.CliPackage = defaultCliTarget
		g.CliAppName = defaultCliTarget
		g.IncludeModel = true
		g.IncludeHandler = true
		g.IncludeParameters = true
		g.IncludeResponses = true
		g.IncludeSupport = true
	}
}

// ForMarkdown configures the options to generate markdown documentation.
func ForMarkdown() Option {
	return func(g *GenOpts) {
		applyStandardLayout(g)
		g.IsClient = false
		g.IsMarkdown = true
		g.IncludeModel = true
		g.skipImports = true
	}
}

// ForMarkdownSite configures the options to generate a folder of markdown pages, for [GenerateMarkdownSite].
func ForMarkdownSite() Option {
	return func(g *GenOpts) {
		ForMarkdown()(g)
		g.IsMarkdownSite = true
	}
}
