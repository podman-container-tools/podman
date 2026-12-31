// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package generator

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/go-openapi/analysis"
	"github.com/go-openapi/loads"
	"github.com/go-openapi/spec"

	templatesrepo "github.com/go-openapi/codegen/templates-repo"

	"github.com/go-swagger/go-swagger/generator/internal/extensions"
	"github.com/go-swagger/go-swagger/generator/internal/language"
)

const (
	// default generation targets structure.
	defaultModelsTarget         = "models"
	defaultServerTarget         = "restapi"
	defaultClientTarget         = "client"
	defaultCliTarget            = "cli"
	defaultOperationsTarget     = "operations"
	defaultClientName           = "rest"
	defaultServerName           = "swagger"
	defaultScheme               = "http"
	defaultImplementationTarget = "implementation"

	winOS                    = "windows"
	readAllFile  fs.FileMode = 0o644 & fs.ModePerm
	readAllDir   fs.FileMode = 0o755 & fs.ModePerm
	readableFile fs.FileMode = 0o600 & fs.ModePerm
	readableDir  fs.FileMode = 0o700 & fs.ModePerm

	sensibleDefaultMapAlloc = 50
)

// TemplateOpts allows for codegen customization.
type TemplateOpts struct {
	Name       string `mapstructure:"name"`
	Source     string `mapstructure:"source"`
	Target     string `mapstructure:"target"`    // folder construction: this either points to a path template or contains the inlined template text
	FileName   string `mapstructure:"file_name"` // file name construction: this either points to a path template or contains the inlined template text
	SkipExists bool   `mapstructure:"skip_exists"`
	SkipFormat bool   `mapstructure:"skip_format"` // not a feature, but for debugging. generated code before formatting might not work because of unused imports.

	// literalPaths makes Target and FileName plain paths, written as given: they are not executed
	// as templates, and the file name is not mangled. The markdown section sets it for --output.
	literalPaths bool
}

// templateName is the key in the templates repository for a template to be rendered.
func (t TemplateOpts) templateName() string {
	return templatesrepo.TemplateName(t.Source)
}

// Path templates.
//
// One file holds both paths of the template it places, as two defines:
// templates/filepaths/server/urlbuilder.gotmpl places templates/server/urlbuilder.gotmpl with
// {{ define "target" }} and {{ define "fileName" }}, named filepathsServerUrlbuilderTarget and
// filepathsServerUrlbuilderFileName.
const (
	pathTemplatesMount = "filepaths" // the shipped path templates are read under this prefix
	targetDefine       = "target"    // the define giving the directory a section entry writes to
	fileNameDefine     = "fileName"  // the define giving the name of the file it writes
)

// pathTemplates names the templates giving the directory and the file a section entry writes to.
//
// A template may be shipped in templates/filepaths, replaced from a template directory, named by
// the configuration as a file of its own, or inlined in the configuration.
func (t TemplateOpts) pathTemplates() (folder, fileName string) {
	return pathTemplateName(t.Target, t.Source, targetDefine), pathTemplateName(t.FileName, t.Source, fileNameDefine)
}

// pathTemplateName returns the name of the define declaring one path of a section entry.
//
// A configured .gotmpl file holds the defines: "mypaths/model.gotmpl" yields mypathsModelTarget
// and mypathsModelFileName. Otherwise the define is the shipped one, under the address of the
// template it places: filepathsServerUrlbuilderTarget for serverUrlbuilder.
//
// configuredPaths declares inlined template text under the same name.
func pathTemplateName(configured, source, define string) string {
	if namesTemplateFile(configured) {
		return templatesrepo.TemplateName(
			path.Join(strings.TrimSuffix(configured, templatesrepo.DefaultExtension), define),
		)
	}

	return templatesrepo.TemplateName(path.Join(pathTemplatesMount, source, define))
}

// namesTemplateFile tells whether a configured path template points to a file or is inlined template text.
func namesTemplateFile(configured string) bool {
	return strings.HasSuffix(configured, templatesrepo.DefaultExtension)
}

// TargetPath returns the target generation path relative to the server package.
//
// This method is used by templates, e.g. with {{ .TargetPath }}
//
// Error cases are prevented by calling Prepare beforehand: an unresolved target fails
// when options are validated, so using this from within a template is safe.
//
// # Example
//
//	Target: ${PWD}/tmp
//	ServerPackage: abc/efg
//
// The server is generated in ${PWD}/tmp/abc/efg and relative TargetPath returned: ../../../tmp.
func (g *GenOpts) TargetPath() string {
	var tgt string
	if g.Target == "" {
		tgt = "." // That's for windows
	} else {
		tgt = g.Target
	}

	tgtAbs, _ := filepath.Abs(tgt)
	srvPkg := filepath.FromSlash(g.LanguageOpts.ManglePackagePath(g.ServerPackage, "server"))
	srvrAbs := filepath.Join(tgtAbs, srvPkg)
	// both paths always share a common path, hence the error case of [filepath.Rel] may be ignored here.
	tgtRel, _ := filepath.Rel(srvrAbs, filepath.Dir(tgtAbs))
	tgtRel = filepath.Join(tgtRel, filepath.Base(tgtAbs))

	return tgtRel
}

// SpecPath returns the path to the spec relative to the server package.
//
// If the spec is remote, it keeps this absolute location.
//
// If spec is not relative to server (e.g. it lives on a different drive on windows),
// then the resolved path is absolute.
//
// This method is used by templates, e.g. with {{ .SpecPath }}
//
// Error cases are prevented by calling Prepare beforehand, so this method is safe to be
// called from templates.
func (g *GenOpts) SpecPath() string {
	if strings.HasPrefix(g.Spec, "http://") || strings.HasPrefix(g.Spec, "https://") {
		return g.Spec
	}
	// Local specifications
	specAbs, _ := filepath.Abs(g.Spec)
	var tgt string
	if g.Target == "" {
		tgt = "." // That's for windows
	} else {
		tgt = g.Target
	}
	tgtAbs, _ := filepath.Abs(tgt)
	srvPkg := filepath.FromSlash(g.LanguageOpts.ManglePackagePath(g.ServerPackage, "server"))
	srvAbs := filepath.Join(tgtAbs, srvPkg)
	specRel, err := filepath.Rel(srvAbs, specAbs)
	if err != nil {
		return specAbs
	}

	return specRel
}

// GoGenerateCommand returns the command invoked by the //go:generate directive emitted in generated server files.
//
// By default this is the bare "swagger" binary, which assumes it is pre-installed and available on $PATH.
//
// When WithGoRunGoGenerate is set, the tool is instead invoked via "go run", following the tools.go pattern for
// tracking build tool dependencies (see issue #3000),
// so `go generate` works without requiring a separately installed swagger binary.
//
// This method is used by templates, e.g. with {{ .GoGenerateCommand }}.
func (g *GenOpts) GoGenerateCommand() string {
	if g.WithGoRunGoGenerate {
		return "go run github.com/go-swagger/go-swagger/cmd/swagger"
	}
	return "swagger"
}

// titleOrDefault infers a name for the app from the title of the spec.
func titleOrDefault(lang *language.Options, specDoc *loads.Document, name, defaultName string) string {
	if strings.TrimSpace(name) == "" {
		if specDoc.Spec().Info != nil && strings.TrimSpace(specDoc.Spec().Info.Title) != "" {
			name = specDoc.Spec().Info.Title
		} else {
			name = defaultName
		}
	}

	return lang.Mangler.GoName(name)
}

// mainNameOrDefault infers a name for a the server binary command (main package).
func mainNameOrDefault(lang *language.Options, specDoc *loads.Document, name, defaultName string) string {
	// *_test won't do as main server name
	return strings.TrimSuffix(titleOrDefault(lang, specDoc, name, defaultName), "Test")
}

func appNameOrDefault(lang *language.Options, specDoc *loads.Document, name, defaultName string) string {
	// *_test won't do as app names
	name = strings.TrimSuffix(titleOrDefault(lang, specDoc, name, defaultName), "Test")
	if name == "" {
		name = lang.Mangler.GoName(defaultName)
	}

	return name
}

func fileExists(target, name string) bool {
	_, err := os.Stat(filepath.Join(target, name))
	return !os.IsNotExist(err)
}

type opRef struct {
	Method string
	Path   string
	Key    string
	ID     string
	Op     *spec.Operation
}

type opRefs []opRef

func (o opRefs) Len() int      { return len(o) }
func (o opRefs) Swap(i, j int) { o[i], o[j] = o[j], o[i] }
func (o opRefs) Less(i, j int) bool {
	return cmp.Or(
		strings.Compare(o[i].Key, o[j].Key),
		strings.Compare(o[i].Path, o[j].Path), // GET /a-b and GET /a_b have the same key
		strings.Compare(o[i].Method, o[j].Method),
	) < 0
}

// gatherOperations returns the operations of the spec by name, restricted to operationIDs if there are any.
//
// An operation is named after its operationId, or else after its method and path. When another operation has this name,
// it is named after its method and path, with a number if that name is taken too: GetItems2.
//
// The names do not depend on the selection.
func gatherOperations(opts *GenOpts, specDoc *analysis.Spec, operationIDs []string) map[string]opRef {
	operationIDs = pruneEmpty(operationIDs)
	mangler := opts.LanguageOpts.Mangler
	var oprefs opRefs
	goNames := make(map[string]struct{}) // Go names that a numbered name must not take

	for method, pathItem := range specDoc.Operations() {
		for path, operation := range pathItem {
			vv := *operation
			oprefs = append(oprefs, opRef{
				Key:    opKey(opts, method, path),
				Method: method,
				Path:   path,
				ID:     vv.ID,
				Op:     &vv,
			})
			if vv.ID != "" {
				goNames[mangler.ExportedName(vv.ID)] = struct{}{}
			}
		}
	}

	sort.Sort(oprefs)

	named := make(map[string]opRef, len(oprefs))
	operations := make(map[string]opRef)
	for _, opr := range oprefs {
		wanted := opr.ID
		if wanted == "" {
			wanted = opr.Key
		}

		nm := wanted
		owner, renamed := named[nm]
		if renamed {
			nm = opr.Key
		}
		_, numbered := named[nm]
		if numbered {
			nm = numberedName(opr.Key, func(name string) bool {
				_, taken := goNames[mangler.ExportedName(name)]

				return taken
			})
		}
		named[nm] = opr
		goNames[mangler.ExportedName(nm)] = struct{}{}

		if len(operationIDs) > 0 && !slices.Contains(operationIDs, opr.ID) && !slices.Contains(operationIDs, nm) {
			continue
		}

		if renamed {
			reportRenamedOperation(opts.diagnostics, opr, owner, wanted, nm, numbered)
		}
		opr.ID = nm
		opr.Op.ID = nm
		operations[nm] = opr
	}

	return operations
}

// numberedName returns the first of name2, name3, ... that is not taken.
func numberedName(name string, taken func(string) bool) string {
	for i := 2; ; i++ {
		if candidate := name + strconv.Itoa(i); !taken(candidate) {
			return candidate
		}
	}
}

// reportRenamedOperation reports that opr is named nm, since owner has the name wanted.
//
// A numbered name is a warning: it changes when the spec gets another operation with the same name.
func reportRenamedOperation(d *diagnostics, opr, owner opRef, wanted, nm string, numbered bool) {
	severity, hint := SeverityHint, ""
	if numbered {
		severity, hint = SeverityWarning, ". Set a unique operationId to choose the name"
	}

	location := pointerTo("paths", opr.Path, strings.ToLower(opr.Method))
	ownerRoute := strings.ToUpper(owner.Method) + " " + owner.Path
	if opr.ID != "" && opr.ID == owner.ID {
		d.reportf(severity, CodeOperationRenamed, location,
			"operation %q is named %s: %s has the same operationId%s", wanted, nm, ownerRoute, hint)

		return
	}

	d.reportf(severity, CodeOperationRenamed, location,
		"operation %q is named %s: %s has the same name%s", wanted, nm, ownerRoute, hint)
}

// errSameRoute wraps the error from checkServerRoutes.
var errSameRoute = errors.New("operations with the same method get the same server route")

// opKey returns the name of an operation without an operationId, built from its method and path.
func opKey(opts *GenOpts, method, pth string) string {
	mangler := opts.LanguageOpts.Mangler

	return mangler.GoName(strings.ToLower(method) + " " + mangler.TitleName(strings.TrimLeft(pth, "/")))
}

// checkServerRoutes returns an error when two selected operations have the same method and paths that path.Clean
// makes equal, such as /a and /a/.
//
// The generated server keys its handlers by method and cleaned path, and the runtime router cleans the request path:
// such a server would serve one operation for both paths and never the other. Operations with different methods on
// /a and /a/ share the route and are accepted.
func checkServerRoutes(opts *GenOpts, specDoc *analysis.Spec, operationIDs []string) error {
	operationIDs = pruneEmpty(operationIDs)

	type route struct {
		method, path, name string
	}
	routes := make(map[string][]route)

	for method, pathItem := range specDoc.Operations() {
		for pth, operation := range pathItem {
			key := opKey(opts, method, pth)
			if len(operationIDs) > 0 && !slices.Contains(operationIDs, operation.ID) && !slices.Contains(operationIDs, key) {
				continue
			}

			name := operation.ID
			if name == "" {
				name = key
			}

			upper := strings.ToUpper(method)
			cleaned := upper + " " + path.Clean(pth)
			routes[cleaned] = append(routes[cleaned], route{method: upper, path: pth, name: name})
		}
	}

	var conflicts []string
	for _, rr := range routes {
		if len(rr) == 1 {
			continue
		}

		slices.SortFunc(rr, func(a, b route) int { return strings.Compare(a.path, b.path) })
		described := make([]string, 0, len(rr))
		for _, r := range rr {
			described = append(described, fmt.Sprintf("%q (%s %s)", r.name, r.method, r.path))
		}
		conflicts = append(conflicts, strings.Join(described, " and "))
	}

	if len(conflicts) == 0 {
		return nil
	}

	slices.Sort(conflicts)

	return fmt.Errorf(
		"%w: %s. The server routes paths that differ only by a trailing slash as one path, "+
			"so it would serve one operation of each group. Merge each group under one path, or change a method",
		errSameRoute, strings.Join(conflicts, "; "),
	)
}

func pruneEmpty(in []string) (out []string) {
	for _, v := range in {
		if v != "" {
			out = append(out, v)
		}
	}

	return out
}

func trimBOM(in string) string {
	return strings.Trim(in, "\xef\xbb\xbf")
}

const (
	securitySchemeAPIKey = "apikey"
	securitySchemeBasic  = "basic"
	securitySchemeOAuth2 = "oauth2"
)

// securitySchemeNames returns the Go name of each security scheme that the spec requires, by scheme.
//
// Schemes such as my-key and my_key have the same Go name. The first one in sorted order keeps it, and the others get a
// number: MyKey, MyKey2. Each rename is reported as a [CodeNameConflict] warning, or is an error with
// [GenOpts.StopOnNameConflict].
//
// The names cover the whole spec, so a scheme has the same name in the API and in each operation.
func securitySchemeNames(opts *GenOpts, specDoc *analysis.Spec, definitions spec.SecurityDefinitions) (map[string]string, error) {
	exported := opts.LanguageOpts.Mangler.ExportedName
	if pascalize, ok := opts.funcMap["pascalize"].(func(string) string); ok {
		exported = pascalize // a plugin may override it
	}

	schemes := make([]string, 0, len(definitions))
	owners := make(map[string]string, len(definitions)) // scheme by Go name
	for _, scheme := range slices.Sorted(slices.Values(specDoc.RequiredSecuritySchemes())) {
		if definitions[scheme] == nil {
			continue
		}

		schemes = append(schemes, scheme)
		if goName := exported(scheme); owners[goName] == "" {
			owners[goName] = scheme
		}
	}

	names := make(map[string]string, len(schemes))
	for _, scheme := range schemes {
		goName := exported(scheme)
		owner := owners[goName]
		if owner == scheme {
			names[scheme] = goName

			continue
		}

		unique := numberedName(goName, func(name string) bool { return owners[name] != "" })
		owners[unique] = scheme
		names[scheme] = unique

		location := pointerTo("securityDefinitions", scheme)
		message := fmt.Sprintf("security scheme %q is named %s instead of %s: security scheme %q has the same Go name. "+
			"Rename one of them to choose the name", scheme, unique, goName, owner)
		if opts.StopOnNameConflict {
			return nil, fmt.Errorf("%s: %s: %w", location, message, ErrNameConflict)
		}
		opts.diagnostics.reportf(SeverityWarning, CodeNameConflict, location, "%s", message)
	}

	return names, nil
}

// gatherSecuritySchemes produces a sorted representation from a map of spec security schemes.
//
// goNames holds the Go name of each scheme: see [securitySchemeNames].
func gatherSecuritySchemes(
	securitySchemes map[string]spec.SecurityScheme, goNames map[string]string, appName, principal, receiver string, nullable bool,
) (GenSecuritySchemes, error) {
	security := make(GenSecuritySchemes, 0, len(securitySchemes))
	for _, scheme := range slices.Sorted(maps.Keys(securitySchemes)) {
		req, err := applyGoCookie(scheme, securitySchemes[scheme])
		if err != nil {
			return nil, err
		}

		isClientCert, err := hasGoClientCert(scheme, req)
		if err != nil {
			return nil, err
		}

		isOAuth2 := strings.EqualFold(req.Type, securitySchemeOAuth2)
		scopes := make([]string, 0, len(req.Scopes))
		genScopes := make([]GenSecurityScope, 0, len(req.Scopes))
		if isOAuth2 {
			for k, v := range req.Scopes {
				scopes = append(scopes, k)
				genScopes = append(genScopes, GenSecurityScope{Name: k, Description: v})
			}
			sort.Strings(scopes)
			slices.SortFunc(genScopes, func(a, b GenSecurityScope) int { return strings.Compare(a.Name, b.Name) })
		}

		security = append(security, GenSecurityScheme{
			AppName:      appName,
			ID:           scheme,
			GoName:       goNames[scheme],
			ReceiverName: receiver,
			Name:         req.Name,
			IsBasicAuth:  strings.EqualFold(req.Type, securitySchemeBasic),
			IsAPIKeyAuth: strings.EqualFold(req.Type, securitySchemeAPIKey) && !isClientCert,
			IsOAuth2:     isOAuth2,
			IsClientCert: isClientCert,
			Scopes:       scopes,
			ScopesDesc:   genScopes,
			Principal:    principal,
			Source:       req.In,
			// from original spec
			Description:      req.Description,
			Type:             strings.ToLower(req.Type),
			In:               req.In,
			Flow:             req.Flow,
			AuthorizationURL: req.AuthorizationURL,
			TokenURL:         req.TokenURL,
			Extensions:       maps.Clone(req.Extensions),

			PrincipalIsNullable: nullable,
		})
	}
	sort.Sort(security)

	return security, nil
}

// applyGoCookie returns an API key scheme with "x-go-cookie" as a scheme with "in": "cookie" and the name of the cookie.
//
// Swagger 2.0 has no API key in a cookie. The spec declares the header which carries it, "Cookie", and x-go-cookie names
// the cookie. Any other scheme with x-go-cookie is an error.
//
// The scheme is a copy: the spec, and the spec the server embeds, keep "in": "header" and "name": "Cookie".
func applyGoCookie(id string, scheme spec.SecurityScheme) (spec.SecurityScheme, error) {
	raw, found := scheme.Extensions[extensions.GoCookie]
	if !found {
		return scheme, nil
	}

	name, ok := raw.(string)
	if !ok {
		return scheme, fmt.Errorf("security scheme %q: %q must be a string, not a %T", id, extensions.GoCookie, raw)
	}

	if !strings.EqualFold(scheme.Type, securitySchemeAPIKey) || scheme.In != "header" || !strings.EqualFold(scheme.Name, "Cookie") {
		return scheme, fmt.Errorf(
			`security scheme %q: %q requires "type": "apiKey", "in": "header" and "name": "Cookie"`, id, extensions.GoCookie,
		)
	}

	if err := (&http.Cookie{Name: name}).Valid(); err != nil { //nolint:gosec // G124: this cookie is never sent
		return scheme, fmt.Errorf("security scheme %q: %q: %q is not a valid cookie name: %w", id, extensions.GoCookie, name, err)
	}

	scheme.In = "cookie"
	scheme.Name = name

	return scheme, nil
}

// hasGoClientCert returns true for a scheme with "x-go-client-cert": true. The credential is the TLS certificate of the
// client.
//
// Swagger 2.0 has no such scheme. The spec declares the header in which a proxy sends the certificate, "Client-Cert"
// (RFC 9440). Any other scheme with x-go-client-cert is an error.
func hasGoClientCert(id string, scheme spec.SecurityScheme) (bool, error) {
	raw, found := scheme.Extensions[extensions.GoClientCert]
	if !found {
		return false, nil
	}

	isClientCert, ok := raw.(bool)
	if !ok {
		return false, fmt.Errorf("security scheme %q: %q must be a boolean, not a %T", id, extensions.GoClientCert, raw)
	}

	if !strings.EqualFold(scheme.Type, securitySchemeAPIKey) || scheme.In != "header" || !strings.EqualFold(scheme.Name, "Client-Cert") {
		return false, fmt.Errorf(
			`security scheme %q: %q requires "type": "apiKey", "in": "header" and "name": "Client-Cert"`, id, extensions.GoClientCert,
		)
	}

	return isClientCert, nil
}

// gatherExtraSchemas produces a sorted list of extra schemas.
//
// ExtraSchemas are inlined types rendered in the same model file.
func gatherExtraSchemas(opts *GenOpts, extraMap map[string]GenSchema) (extras GenSchemaList) {
	extraKeys := make([]string, 0, len(extraMap))
	for k := range extraMap {
		extraKeys = append(extraKeys, k)
	}
	sort.Strings(extraKeys)
	for _, k := range extraKeys {
		// figure out if top level validations are needed
		p := extraMap[k]
		p.HasValidations = shallowValidationLookup(p)
		warnEmptyAdditionalProperties(opts.diagnostics, p)
		planEnums(opts.LanguageOpts.Mangler, opts.diagnostics, "", &p)
		if opts.ValidationConstants {
			planValidationConstants(opts.LanguageOpts.Mangler, &p)
		}
		extras = append(extras, p)
	}
	return extras
}

func dumpData(w io.Writer, data any) error {
	bb, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintln(w, string(bb))

	return nil
}
