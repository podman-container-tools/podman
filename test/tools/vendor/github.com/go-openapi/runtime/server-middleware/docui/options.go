// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package docui

import (
	"net/http"
	"net/url"
	"strings"
)

const (
	// constants that are common to all UI-serving middlewares.
	defaultDocsPath  = "docs"
	defaultDocsURL   = "/swagger.json"
	defaultDocsTitle = "API Documentation"

	contentTypeHeader = "Content-Type"
	applicationJSON   = "application/json"
)

// UIMiddleware is a function returning a http middleware which accepts UI [Option].
type UIMiddleware func(...Option) func(http.Handler) http.Handler

// Option to tune your swagger documentation UI middleware.
//
// Options may be combined to alter the route at which the UI asset is served,
// the URL of the spec document, the source URL of the UI asset and the title of the UI page.
//
// The embedded js scriptlet served may be modified using [WithUITemplate].
type Option func(*options)

// SpecOption can be applied to the [ServeSpec] middleware.
type SpecOption func(*specOptions)

// SwaggerUIOptions define a group of extra options specific to the SwaggerUI component.
type SwaggerUIOptions struct {
	// OAuth2CallbackURL sets the URL called after OAuth2 login
	OAuth2CallbackURL string

	// Defines the URL of the swagger UI assets with presets.
	//
	// Default: https://unpkg.com/swagger-ui-dist/swagger-ui-standalone-preset.js
	SwaggerPresetURL string

	// Defines style sheet URL.
	//
	// Default: https://unpkg.com/swagger-ui-dist/swagger-ui.css
	SwaggerStylesURL string

	// Define the favicons URLs.
	//
	// Defaults:
	//
	//   - 16x16: https://unpkg.com/swagger-ui-dist/favicon-16x16.png
	//   - 32x32: https://unpkg.com/swagger-ui-dist/favicon-32x32.png
	Favicon32 string
	Favicon16 string

	// SpecValidator shows a badge with the result of the validation of the spec by https://validator.swagger.io.
	//
	// The page sends the URL of the spec to this site, unless this URL is on localhost.
	// The validator then downloads the spec, so it only works with a public URL.
	//
	// Default: false
	SpecValidator bool
}

// RedocOptions define a group of extra options specific to the Redoc component.
type RedocOptions struct {
	// Telemetry lets Redoc v3 send usage data to Redocly.
	//
	// Redoc v2 has no telemetry and ignores this option.
	// The data collected is documented at https://redocly.com/docs/redoc/v3.x/telemetry.
	//
	// Default: false
	Telemetry bool
}

func (o *SwaggerUIOptions) applySwaggerUIDefaults() {
	if o.SwaggerPresetURL == "" {
		o.SwaggerPresetURL = swaggerPresetLatest
	}
	if o.SwaggerStylesURL == "" {
		o.SwaggerStylesURL = swaggerStylesLatest
	}
	if o.Favicon16 == "" || o.Favicon32 == "" {
		o.Favicon16 = swaggerFavicon16Latest
		o.Favicon32 = swaggerFavicon32Latest
	}
}

type (
	options struct {
		SwaggerUIOptions
		RedocOptions

		// BasePath for the UI, defaults to: /
		BasePath string

		// Path combines with BasePath to construct the path to the UI, defaults to: "docs".
		Path string

		// SpecURL is the URL of the spec document.
		SpecURL string

		// SpecURLs lists the spec documents of a page with a selector. It is empty when there is only one.
		SpecURLs []NamedSpecURL

		// Title for the documentation site, default to: API documentation
		Title string

		// Template specifies a custom template to serve the UI
		Template string

		// AssetsURL points to the js asset that generates the documentation page.
		AssetsURL string

		// redocV2 selects the Redoc v2 template and assets.
		redocV2 bool
	}

	specOptions struct {
		Path     string
		Document string
	}
)

////////////////////////////////////////////////////////////
// Common UI options
////////////////////////////////////////////////////////////

// WithUIBasePath sets the base path from where to serve the UI assets.
//
// Default: "/"
func WithUIBasePath(base string) Option {
	return func(o *options) {
		if !strings.HasPrefix(base, "/") {
			base = "/" + base
		}
		o.BasePath = base
	}
}

// WithUIPath sets the path from where to serve the UI assets (i.e. /{basepath}/{path}).
//
// Default: "docs"
func WithUIPath(pth string) Option {
	return func(o *options) {
		o.Path = pth
	}
}

// WithUITitle sets the title of the UI.
//
// Default: "API documentation"
func WithUITitle(title string) Option {
	return func(o *options) {
		o.Title = title
	}
}

// WithUIAssetsURL sets the URL from where to fetch the js assets.
//
// Defaults:
//
//   - for Redoc: https://cdn.jsdelivr.net/npm/redoc@3/bundles/redoc.standalone.js
//     (https://cdn.jsdelivr.net/npm/redoc@2/bundles/redoc.standalone.js with [WithRedocV2])
//   - for RapiDoc, this defaults to: https://unpkg.com/rapidoc/dist/rapidoc-min.js
//   - for SwaggerUI: https://unpkg.com/swagger-ui-dist/swagger-ui-bundle.js
func WithUIAssetsURL(assets string) Option {
	return func(o *options) {
		o.AssetsURL = assets
	}
}

// WithUITemplate allows to set a custom template for the UI.
//
// This allows the caller to fully customize the rendered UI, using the advanced options
// provided by any UI.
//
// The UI [middleware] will panic if the template does not parse or execute properly.
//
// Reference documentations to customize your js scriptlet:
//
//   - for Redoc: https://github.com/Redocly/redoc/blob/main/docs/deployment/html.md
//   - for RapiDoc: https://github.com/rapi-doc/RapiDoc
//   - for SwaggerUI: https://github.com/swagger-api/swagger-ui
func WithUITemplate[StringOrBytes ~string | ~[]byte](tpl StringOrBytes) Option {
	return func(o *options) {
		o.Template = string(tpl)
	}
}

// WithSpecURL sets the URL of the spec document.
//
// Defaults to: /swagger.json
//
// Use [WithSpecURLs] to display several documents.
func WithSpecURL(u string) Option {
	return func(o *options) {
		o.SpecURL = u
	}
}

////////////////////////////////////////////////////////////
// SwaggerUI UI options
////////////////////////////////////////////////////////////

// WithSwaggerUIOptions sets the options specific to [SwaggerUI].
//
// Other UIs ignore this option.
func WithSwaggerUIOptions(opts SwaggerUIOptions) Option {
	return func(o *options) {
		o.SwaggerUIOptions = opts
	}
}

////////////////////////////////////////////////////////////
// Redoc UI options
////////////////////////////////////////////////////////////

// WithRedocOptions sets the options specific to [Redoc].
//
// Other UIs ignore this option.
func WithRedocOptions(opts RedocOptions) Option {
	return func(o *options) {
		o.RedocOptions = opts
	}
}

// WithRedocV2 makes [Redoc] and [UseRedoc] serve Redoc v2 instead of v3.
//
// The default template loads the Redoc v3 bundle as an ES module (<script type="module">).
// The Redoc v2 bundle does not load as a module.
//
// With this option, the default template loads the bundle as a classic script and
// the default assets URL points to Redoc v2. Use this option if you set
// [WithUIAssetsURL] to a Redoc v2 bundle.
//
// [WithUITemplate] and [WithUIAssetsURL] still override these defaults.
//
// Other UIs ignore this option.
func WithRedocV2() Option {
	return func(o *options) {
		o.redocV2 = true
	}
}

////////////////////////////////////////////////////////////
// Spec options
////////////////////////////////////////////////////////////

// WithSpecPath sets the path of the spec document.
//
// This is "/swagger.json" by default.
func WithSpecPath(pth string) SpecOption {
	return func(o *specOptions) {
		if pth == "" {
			return
		}

		o.Path = pth
	}
}

// WithSpecPathFromOptions reuses the same SpecPath as the one specified in
// a set of UI [Option] (extract the path from the URL provided by [WithSpecURL]).
func WithSpecPathFromOptions(opts ...Option) SpecOption {
	return func(o *specOptions) {
		uiOpts := optionsWithDefaults(opts)

		// If the spec URL is provided, there is a non-default path to serve the spec.
		//
		// This makes sure that the UI middleware is aligned with the Spec middleware.
		u, _ := url.Parse(uiOpts.SpecURL)

		if u.Path == "" {
			return
		}

		o.Path = u.Path
	}
}

func optionsWithDefaults(opts []Option, prepend ...Option) options {
	o := options{
		BasePath: "/",
		Path:     defaultDocsPath,
		SpecURL:  defaultDocsURL,
		Title:    defaultDocsTitle,
	}

	prepend = append(prepend, opts...)
	for _, apply := range prepend {
		apply(&o)
	}
	o.resolveSpecURLs()

	return o
}

func specOptionsWithDefaults(opts []SpecOption) specOptions {
	o := specOptions{
		Path: defaultDocsURL,
	}

	for _, apply := range opts {
		apply(&o)
	}

	if !strings.HasPrefix(o.Path, "/") {
		o.Path = "/" + o.Path
	}

	return o
}
