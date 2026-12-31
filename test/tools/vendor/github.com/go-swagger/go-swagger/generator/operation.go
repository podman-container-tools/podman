// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package generator

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/sync/errgroup"

	"github.com/go-openapi/analysis"
	"github.com/go-openapi/loads"
	"github.com/go-openapi/runtime"
	"github.com/go-openapi/spec"
	"github.com/go-swagger/go-swagger/generator/internal/extensions"
	"github.com/go-swagger/go-swagger/generator/internal/goident"
	"github.com/go-swagger/go-swagger/generator/internal/naming"
	"github.com/go-swagger/go-swagger/generator/internal/pkgnames"
	"github.com/go-swagger/go-swagger/generator/internal/specs"
)

const (
	timeoutName = "timeout"
	contextName = "context"
)

var (
	timeoutVarNamePreferences = []string{
		timeoutName,
		"requestTimeout",
		"httpRequestTimeout",
		"swaggerTimeout",
		"operationTimeout",
		"opTimeout",
		"operTimeout",
	}

	contextVarNamePreferences = []string{
		contextName,
		"requestContext",
		"httpRequestContext",
		"swaggerContext",
		"operationContext",
		"opContext",
		"operContext",
	}

	multipartFormNamePreferences = []string{
		"MultipartForm",
		"RequestMultipartForm",
		"HTTPMultipartForm",
		"SwaggerMultipartForm",
		"OperationMultipartForm",
		"OpMultipartForm",
	}
)

// GenerateServerOperation generates a parameter model, parameter validator, http handler implementations for a given operation.
//
// It also generates an operation handler interface that uses the parameter model for handling a valid request.
// Allows for specifying a list of tags to include only certain tags for the generation.
func GenerateServerOperation(operationNames []string, opts *GenOpts) error {
	if err := opts.Prepare(); err != nil {
		return err
	}

	specDoc, analyzed, err := analyzeSpec(opts)
	if err != nil {
		return err
	}
	analyzed = prepareHierarchies(specDoc, analyzed, opts)

	ops := gatherOperations(opts, analyzed, operationNames)
	if len(ops) == 0 {
		return errors.New("no operations were selected")
	}

	// Building an operation may add anonymous structs to the shared spec (see makeNewStruct),
	// so operations are built one at a time, in a stable order which keeps the names of these structs stable.
	// Only rendering runs in parallel.
	serverPackage := opts.LanguageOpts.ManglePackagePath(opts.ServerPackage, defaultServerTarget)
	built := make([]GenOperation, 0, len(ops))
	for _, operationName := range slices.Sorted(maps.Keys(ops)) {
		opRef := ops[operationName]
		generator := operationGenerator{
			Name:                 operationName,
			Method:               opRef.Method,
			Path:                 opRef.Path,
			BasePath:             specDoc.BasePath(),
			ServerPackage:        serverPackage,
			Operation:            *opRef.Op,
			SecurityRequirements: analyzed.SecurityRequirementsFor(opRef.Op),
			SecurityDefinitions:  analyzed.SecurityDefinitionsFor(opRef.Op),
			Target:               filepath.Join(opts.Target, filepath.FromSlash(serverPackage)),
			Doc:                  specDoc,
			Analyzed:             analyzed,
		}
		// injects inherited global options into the generator.
		generator.applyOptions(opts)

		op, err := generator.Build()
		if err != nil {
			return err
		}

		if opts.DumpData {
			// dump the data model for debugging or introspection purpose
			// (e.g. for users trying to construct custom templates).
			if err := dumpOperations(GenOperations{op}); err != nil {
				return err
			}

			continue
		}

		built = append(built, op)
	}

	if opts.DumpData {
		return nil
	}

	if err := checkOperationPackages(opts, built); err != nil {
		return err
	}

	limit := max(opts.Parallel, 1)

	var genGroup errgroup.Group
	genGroup.SetLimit(limit)
	for i := range built {
		op := &built[i]
		genGroup.Go(func() error {
			return newRenderer(opts).renderOperation(op)
		})
	}

	return opts.finish(genGroup.Wait())
}

// checkOperationPackages runs [checkOperationNames] on built, one package at a time, in the order of package names.
func checkOperationPackages(opts *GenOpts, built []GenOperation) error {
	byPackage := make(map[string][]GenOperation)
	for _, op := range built {
		byPackage[op.Package] = append(byPackage[op.Package], op)
	}

	for _, pkg := range slices.Sorted(maps.Keys(byPackage)) {
		if err := checkOperationNames(opts.StopOnNameConflict, opts.diagnostics, opts.LanguageOpts.Mangler, pkg, byPackage[pkg]); err != nil {
			return err
		}
	}

	return nil
}

type operationGenerator struct {
	Authorized        bool
	IncludeHandler    bool
	IncludeParameters bool
	IncludeResponses  bool
	IncludeValidator  bool
	DumpData          bool

	Principal            string
	Target               string
	Base                 string
	Name                 string
	Method               string
	Path                 string
	BasePath             string
	APIPackage           string
	ModelsPackage        string
	ServerPackage        string
	ClientPackage        string
	Operation            spec.Operation
	SecurityRequirements [][]analysis.SecurityRequirement
	SecurityDefinitions  map[string]spec.SecurityScheme
	Tags                 []string
	DefaultScheme        string
	DefaultProduces      string
	DefaultConsumes      string
	Doc                  *loads.Document
	Analyzed             *analysis.Spec
	GenOpts              *GenOpts
}

// Build the data model of a single operation.
//
// Build may add definitions to the shared spec: do not call it concurrently.
func (o *operationGenerator) Build() (GenOperation, error) {
	defaultImports, err := newImportsBuilder(o.GenOpts).defaultImports()
	if err != nil {
		return GenOperation{}, err
	}

	apiPackage := o.GenOpts.LanguageOpts.ManglePackagePath(o.GenOpts.APIPackage, defaultOperationsTarget)
	imports, err := newImportsBuilder(o.GenOpts).initImports(
		filepath.Join(o.GenOpts.LanguageOpts.ManglePackagePath(o.GenOpts.ServerPackage, defaultServerTarget), apiPackage),
	)
	if err != nil {
		return GenOperation{}, err
	}

	if err = pkgnames.EnsureDedupedImports(defaultImports, imports); err != nil {
		// no import comes from the spec yet: an error here is a go-swagger bug
		return GenOperation{}, err
	}

	bldr := codeGenOpBuilder{
		DefaultImports: defaultImports,
		Imports:        imports,
	}
	// The operation builder inherits most of its settings from the parent generator.
	bldr.applyGeneratorSettings(o)
	_, tags, _ := bldr.analyzeTags()

	op, err := bldr.MakeOperation()
	if err != nil {
		return GenOperation{}, err
	}

	op.Tags = tags

	return op, nil
}

// applyOptions propagates all relevant top-level options to the generator.
func (o *operationGenerator) applyOptions(opts *GenOpts) {
	o.APIPackage = opts.LanguageOpts.ManglePackagePath(opts.APIPackage, defaultOperationsTarget)
	o.ModelsPackage = opts.LanguageOpts.ManglePackagePath(opts.ModelPackage, defaultModelsTarget)
	o.ClientPackage = opts.LanguageOpts.ManglePackagePath(opts.ClientPackage, defaultClientTarget)
	o.Principal = pkgnames.PrincipalAlias(opts.Principal)
	o.Base = opts.Target
	o.Tags = opts.Tags
	o.IncludeHandler = opts.IncludeHandler
	o.IncludeParameters = opts.IncludeParameters
	o.IncludeResponses = opts.IncludeResponses
	o.IncludeValidator = opts.IncludeValidator
	o.DumpData = opts.DumpData
	o.DefaultScheme = opts.DefaultScheme
	o.DefaultProduces = opts.DefaultProduces
	o.DefaultConsumes = opts.DefaultConsumes
	o.GenOpts = opts
}

type codeGenOpBuilder struct {
	Authed           bool
	IncludeValidator bool

	Name                string
	Method              string
	Path                string
	BasePath            string
	APIPackage          string
	APIPackageAlias     string
	RootAPIPackage      string
	ModelsPackage       string
	Principal           string
	Target              string
	Operation           spec.Operation
	Doc                 *loads.Document
	PristineDefs        *loads.Document
	Analyzed            *analysis.Spec
	DefaultImports      map[string]string
	Imports             map[string]string
	DefaultScheme       string
	DefaultProduces     string
	DefaultConsumes     string
	Security            [][]analysis.SecurityRequirement
	SecurityDefinitions map[string]spec.SecurityScheme
	ExtraSchemas        map[string]GenSchema
	GenOpts             *GenOpts

	// numbered holds the parameters and the headers of the current response whose Go name got a number, by member: see
	// [memberNames.numbered]
	numbered map[string]bool
}

func (b *codeGenOpBuilder) MakeOperation() (GenOperation, error) {
	// NOTE: we assume flatten is enabled by default (i.e. complex constructs are resolved from the models package),
	// but do not assume the spec is necessarily fully flattened (i.e. all schemas moved to definitions).
	//
	// Fully flattened means that all complex constructs are present as
	// definitions and models produced accordingly in ModelsPackage,
	// whereas minimal flatten simply ensures that there are no weird $ref's in the spec.
	//
	// When some complex anonymous constructs are specified, extra schemas are produced in the operations package.
	//
	// In all cases, resetting definitions to the _original_ (untransformed) spec is not an option:
	// we take from there the spec possibly already transformed by the GenDefinitions stage.
	resolver := newTypeResolver(
		b.GenOpts.LanguageOpts.ManglePackageName(b.ModelsPackage, defaultModelsTarget),
		b.Doc,
		b.GenOpts,
	)
	receiver := "o"
	operation := b.Operation

	// handle the parameters for this operation
	paramsForOperation := b.Analyzed.ParamsFor(b.Method, b.Path)

	// sanitize & deconflict names
	idMapping, timeoutName, ctxName, err := b.paramMappings(paramsForOperation)
	if err != nil {
		return GenOperation{}, err
	}

	// categorize all parameters with all characteristics that matter to code generation.
	splitParams := newParamFlags(b, receiver, resolver, idMapping, len(paramsForOperation))
	err = splitParams.handleParameters(paramsForOperation)
	if err != nil {
		return GenOperation{}, err
	}

	// handle responses: categorize responses with all characteristics that matter to code generation.
	splitResponses := newResponseFlags(b, receiver, resolver)
	if errResp := splitResponses.handleResponses(operation.Responses); errResp != nil {
		return GenOperation{}, errResp
	}

	swaggerSpec := resolver.Doc.Spec()
	schemes, extraSchemes := specs.URISchemes(swaggerSpec, operation)
	originalSchemes := operation.Schemes
	originalExtraSchemes := specs.ExtraSchemes(operation.Extensions)
	produces := producesOrDefault(operation.Produces, swaggerSpec.Produces, b.DefaultProduces)
	consumes := producesOrDefault(operation.Consumes, swaggerSpec.Consumes, b.DefaultConsumes)

	allResponses := slices.Clone(splitResponses.responses) // all coded responses, successes included
	if splitResponses.defaultResponse != nil {
		allResponses = append(allResponses, *splitResponses.defaultResponse)
	}
	if undecodable := undecodableResponses(produces, allResponses...); len(undecodable) > 0 {
		b.GenOpts.diagnostics.reportf(SeverityWarning, CodeUndecodableMedia, pointerTo("paths", b.Path, strings.ToLower(b.Method)),
			`operation %q produces only %s, which cannot decode the object, array or map schema of response(s) %s. `+
				`If the server sends JSON, add application/json to "produces"`,
			b.Name, strings.Join(produces, ", "), strings.Join(undecodable, ", "),
		)
	}
	if body := undecodableBody(consumes, splitParams.params...); body != "" {
		b.GenOpts.diagnostics.reportf(SeverityWarning, CodeUndecodableMedia, pointerTo("paths", b.Path, strings.ToLower(b.Method)),
			`operation %q consumes only %s, which cannot decode the object, array or map schema of body parameter %q. `+
				`If the client sends JSON, add application/json to "consumes"`,
			b.Name, strings.Join(consumes, ", "), body,
		)
	}

	var importTarget string
	if !b.GenOpts.skipImports {
		importTarget, err = b.GenOpts.targetImport()
		if err != nil {
			return GenOperation{}, errTarget(b.GenOpts.Target, err)
		}
	}

	securityDefinitions, err := b.makeSecuritySchemes(receiver)
	if err != nil {
		return GenOperation{}, err
	}

	return GenOperation{
		GenCommon: GenCommon{
			Copyright:        b.GenOpts.Copyright,
			TargetImportPath: importTarget,
		},
		Package:              b.GenOpts.LanguageOpts.ManglePackageName(b.APIPackage, defaultOperationsTarget),
		PackageAlias:         b.APIPackageAlias,
		RootPackage:          b.RootAPIPackage,
		Name:                 b.Name,
		Method:               b.Method,
		Path:                 b.Path,
		BasePath:             b.BasePath,
		Tags:                 operation.Tags,
		UseTags:              len(operation.Tags) > 0 && !b.GenOpts.SkipTagPackages,
		Description:          trimBOM(operation.Description),
		ReceiverName:         receiver,
		DefaultImports:       b.DefaultImports,
		Imports:              b.Imports,
		Params:               splitParams.params,
		ServerParams:         splitParams.serverParams,
		Summary:              trimBOM(operation.Summary),
		QueryParams:          splitParams.qp,
		PathParams:           splitParams.pp,
		HeaderParams:         splitParams.hp,
		FormParams:           splitParams.fp,
		HasQueryParams:       splitParams.hasQueryParams,
		HasPathParams:        splitParams.hasPathParams,
		HasHeaderParams:      splitParams.hasHeaderParams,
		HasFormParams:        splitParams.hasFormParams,
		HasFormValueParams:   splitParams.hasFormValueParams,
		HasFileParams:        splitParams.hasFileParams,
		HasBodyParams:        splitParams.hasBodyParams,
		HasStreamingForm:     splitParams.hasStreamingForm,
		HasStreamingResponse: splitResponses.hasStreamingResponse,
		MultipartFormName:    splitParams.multipartFormName,
		Authorized:           b.Authed,
		Security:             b.makeSecurityRequirements(receiver), // resolved security requirements, for codegen
		SecurityDefinitions:  securityDefinitions,
		SecurityRequirements: specs.SecurityRequirements(operation.Security), // raw security requirements, for doc
		Principal:            b.Principal,
		Responses:            splitResponses.responses,
		DefaultResponse:      splitResponses.defaultResponse,
		SuccessResponse:      splitResponses.successResponse,
		SuccessResponses:     splitResponses.successResponses,
		ExtraSchemas:         gatherExtraSchemas(b.GenOpts, b.ExtraSchemas),
		Schemes:              schemeOrDefault(schemes, b.DefaultScheme),
		SchemeOverrides:      originalSchemes,      // raw operation schemes, for doc
		ProducesMediaTypes:   produces,             // resolved produces, for codegen
		ConsumesMediaTypes:   consumes,             // resolved consumes, for codegen
		Produces:             operation.Produces,   // for doc
		Consumes:             operation.Consumes,   // for doc
		ExtraSchemes:         extraSchemes,         // resolved schemes, for codegen
		ExtraSchemeOverrides: originalExtraSchemes, // raw operation extra schemes, for doc
		TimeoutName:          timeoutName,          // deconflicted names for internal fields (and methods)
		ContextName:          ctxName,
		Extensions:           maps.Clone(operation.Extensions),
		PathExtensions:       pathExtensions(b.Doc, b.Path),
		StrictResponders:     b.GenOpts.StrictResponders,
		PrincipalIsNullable:  pkgnames.PrincipalIsNullable(b.GenOpts.Principal, b.GenOpts.PrincipalCustomIface),
		ExternalDocs:         trimExternalDoc(operation.ExternalDocs),
		ReturnErrors:         b.GenOpts.ReturnErrors,
		WantsGetters:         b.GenOpts.WantsGetters,
		GenOpts:              b.GenOpts,
	}, nil
}

func (b *codeGenOpBuilder) MakeResponse(receiver, name string, isSuccess bool, resolver *typeResolver, code int, resp spec.Response) (GenResponse, error) {
	// assume minimal flattening has been carried on, so there is not $ref in response (but some may remain in response schema)
	examples := make(GenResponseExamples, 0, len(resp.Examples))
	for k, v := range resp.Examples {
		examples = append(examples, GenResponseExample{MediaType: k, Example: v})
	}
	sort.Sort(examples)

	res := GenResponse{
		Package:          b.GenOpts.LanguageOpts.ManglePackageName(b.APIPackage, defaultOperationsTarget),
		ModelsPackage:    b.ModelsPackage,
		ReceiverName:     receiver,
		Name:             name,
		Description:      trimBOM(resp.Description),
		DefaultImports:   b.DefaultImports,
		Imports:          b.Imports,
		IsSuccess:        isSuccess,
		Code:             code,
		Method:           b.Method,
		Path:             b.Path,
		Extensions:       maps.Clone(resp.Extensions),
		StrictResponders: b.GenOpts.StrictResponders,
		OperationName:    b.Name,
		Examples:         examples,
		ReturnErrors:     b.GenOpts.ReturnErrors,
	}

	mangle := b.GenOpts.LanguageOpts.Mangler.GoName

	// prepare response headers
	goNames, err := b.resolveHeaderNames(resp, code)
	if err != nil {
		return GenResponse{}, err
	}
	for hName, header := range resp.Headers {
		hdr, err := b.MakeHeader(receiver, hName, goNames[hName], header)
		if err != nil {
			return GenResponse{}, err
		}
		if mangler := b.GenOpts.LanguageOpts.Mangler; mangler != nil {
			planHeaderEnums(mangler, b.GenOpts.diagnostics, b.GenOpts.WantsEnumTypes, name,
				pointerTo("paths", b.Path, strings.ToLower(b.Method), "responses", responseCode(code), "headers", hName), &hdr)
		}
		res.Headers = append(res.Headers, hdr)
	}
	sort.Sort(res.Headers)

	if resp.Schema != nil {
		// resolve schema model
		schema, ers := b.buildOperationSchema(fmt.Sprintf("%q", name), name+"Body", mangle(name+"Body"), receiver, "i", resp.Schema, resolver, true)
		if ers != nil {
			return GenResponse{}, ers
		}
		res.Schema = &schema
	}

	if headersNeedStrfmt(res.Headers) {
		// Register the strfmt import on a response-scoped copy of the imports
		// map. Mutating the shared b.Imports would leak the import into the
		// parameters template, which already declares strfmt on its own (#1769).
		imports := maps.Clone(b.Imports)
		if imports == nil {
			imports = make(map[string]string)
		}
		imports["strfmt"] = "github.com/go-openapi/strfmt"
		res.Imports = imports
	}

	return res, nil
}

// responseCode returns the key of a response in the responses of an operation: its status code, or "default" when code
// is -1.
func responseCode(code int) string {
	if code < 0 {
		return "default"
	}

	return strconv.Itoa(code)
}

// MakeHeader builds the header name of a response. goName is its Go name, or empty to derive it from name.
func (b *codeGenOpBuilder) MakeHeader(receiver, name, goName string, hdr spec.Header) (GenHeader, error) {
	tpe := b.simpleResolvedType(hdr.Type, hdr.Format, hdr.Items, &hdr.CommonValidations)
	if nullable := nullableExtension(hdr.Extensions); nullable != nil && !tpe.IsArray {
		// x-nullable renders a header as a pointer, to tell an empty header from a missing one.
		// An array is never a pointer: a nil slice is a missing header.
		tpe.IsNullable = *nullable
	}

	id := goName
	if id == "" {
		id = goident.ExtensionName(hdr.Extensions, name, b.GenOpts.LanguageOpts.Mangler)
	}
	res := GenHeader{
		sharedValidations: sharedValidations{
			Required:          true,
			SchemaValidations: hdr.Validations(), // NOTE: Required is not defined by the Swagger schema for header. Set arbitrarily to true for convenience in templates.
		},
		resolvedType:     tpe,
		Package:          b.GenOpts.LanguageOpts.ManglePackageName(b.APIPackage, defaultOperationsTarget),
		ReceiverName:     receiver,
		ID:               id,
		GoName:           id,
		Name:             name,
		Path:             fmt.Sprintf("%q", name),
		ValueExpression:  fmt.Sprintf("%s.%s", receiver, id),
		Description:      trimBOM(hdr.Description),
		Default:          hdr.Default,
		HasDefault:       hdr.Default != nil,
		Extensions:       maps.Clone(hdr.Extensions),
		Converter:        stringConverters[tpe.GoType],
		Formatter:        stringFormatters[tpe.GoType],
		ZeroValue:        tpe.Zero(),
		CollectionFormat: hdr.CollectionFormat,
		IndexVar:         "i",
	}
	res.HasValidations, res.HasSliceValidations = b.HasValidations(hdr.CommonValidations, res.resolvedType)

	hasChildValidations := false
	if hdr.Items != nil {
		itemsName, varName := b.itemNames(responseHeaderKey(name), name, id, hdr.Extensions)
		pi, err := b.MakeHeaderItem(receiver, itemsName+" "+res.IndexVar, res.IndexVar+"i", "fmt.Sprintf(\"%s.%v\", \"header\", "+res.IndexVar+")", varName, hdr.Items, nil)
		if err != nil {
			return GenHeader{}, err
		}
		res.Child = &pi
		hasChildValidations = pi.HasValidations
	}
	// we feed the GenHeader structure the same way as we do for
	// GenParameter, even though there is currently no actual validation
	// for response headers.
	res.HasValidations = res.HasValidations || hasChildValidations

	return res, nil
}

// itemVarName returns the variable name of the items of the array parameter or header name.
//
// The name is mangled once, then gets "I". Each deeper level appends another "I" without mangling again, so the
// templates build the same names by concatenation: "workspace_id" gives "workspaceIDI", then "workspaceIDII".
func itemVarName(mangler naming.Mangler, name string) string {
	return mangler.VarName(name) + "I"
}

func (b *codeGenOpBuilder) MakeHeaderItem(receiver, paramName, indexVar, path, valueExpression string, items, _ *spec.Items) (GenItems, error) {
	var res GenItems
	res.resolvedType = b.simpleResolvedType(items.Type, items.Format, items.Items, &items.CommonValidations)
	res.sharedValidations = sharedValidations{
		Required:          false,
		SchemaValidations: items.Validations(),
	}
	b.bindValidationConstants(&res.sharedValidations, b.parameterItemConstPrefix(paramName), res.GoType, res.resolvedType)
	res.Name = paramName
	res.Path = path
	res.Location = "header"
	res.ValueExpression = valueExpression
	res.CollectionFormat = items.CollectionFormat
	res.Converter = stringConverters[res.GoType]
	res.Formatter = stringFormatters[res.GoType]
	res.IndexVar = indexVar
	res.HasValidations, res.HasSliceValidations = b.HasValidations(items.CommonValidations, res.resolvedType)
	res.IsEnumCI = b.GenOpts.AllowEnumCI || hasEnumCI(items.Extensions)
	res.Extensions = maps.Clone(items.Extensions)

	if items.Items == nil {
		return res, nil
	}

	// resolve items in header

	// Recursively follows nested arrays
	// IMPORTANT! transmitting a ValueExpression consistent with the parent's one
	hi, err := b.MakeHeaderItem(receiver, paramName+" "+indexVar, indexVar+"i", "fmt.Sprintf(\"%s.%v\", \"header\", "+indexVar+")", res.ValueExpression+"I", items.Items, items)
	if err != nil {
		return GenItems{}, err
	}
	res.Child = &hi
	hi.Parent = &res
	// Propagates HasValidations flag to outer Items definition (currently not in use: done to remain consistent with parameters)
	res.HasValidations = res.HasValidations || hi.HasValidations

	return res, nil
}

// HasValidations resolves the validation status for simple schema objects.
func (b *codeGenOpBuilder) HasValidations(sh spec.CommonValidations, rt resolvedType) (hasValidations bool, hasSliceValidations bool) {
	hasSliceValidations = sh.HasArrayValidations() || sh.HasEnum()
	hasValidations = sh.HasNumberValidations() || sh.HasStringValidations() || hasSliceValidations || hasFormatValidation(rt)

	return hasValidations, hasSliceValidations
}

func (b *codeGenOpBuilder) MakeParameterItem(receiver, paramName, indexVar, path, valueExpression, location string, resolver *typeResolver, items, _ *spec.Items) (GenItems, error) {
	var res GenItems
	res.resolvedType = b.simpleResolvedType(items.Type, items.Format, items.Items, &items.CommonValidations)

	res.sharedValidations = sharedValidations{
		Required:          false,
		SchemaValidations: items.Validations(),
	}
	b.bindValidationConstants(&res.sharedValidations, b.parameterItemConstPrefix(paramName), res.GoType, res.resolvedType)
	res.Name = paramName
	res.Path = path
	res.Location = location
	res.ValueExpression = valueExpression
	res.CollectionFormat = items.CollectionFormat
	res.Converter = stringConverters[res.GoType]
	res.Formatter = stringFormatters[res.GoType]
	res.IndexVar = indexVar

	res.HasValidations, res.HasSliceValidations = b.HasValidations(items.CommonValidations, res.resolvedType)
	res.IsEnumCI = b.GenOpts.AllowEnumCI || hasEnumCI(items.Extensions)
	res.Extensions = maps.Clone(items.Extensions)
	res.NeedsIndex = res.HasValidations || res.Converter != "" || (res.IsCustomFormatter && !res.SkipParse)

	if items.Items == nil {
		return res, nil
	}

	// recurse over items in parameter

	// Recursively follows nested arrays
	// IMPORTANT! transmitting a ValueExpression consistent with the parent's one
	pi, err := b.MakeParameterItem(receiver, paramName+" "+indexVar, indexVar+"i", "fmt.Sprintf(\"%s.%v\", "+path+", "+indexVar+")", res.ValueExpression+"I", location, resolver, items.Items, items)
	if err != nil {
		return GenItems{}, err
	}
	res.Child = &pi
	pi.Parent = &res
	// Propagates HasValidations flag to outer Items definition
	res.HasValidations = res.HasValidations || pi.HasValidations
	res.NeedsIndex = res.NeedsIndex || pi.NeedsIndex

	return res, nil
}

func (b *codeGenOpBuilder) MakeParameter(receiver string, resolver *typeResolver, param spec.Parameter, idMapping map[string]map[string]string) (GenParameter, error) {
	var child *GenItems
	// id, err:= b.inferParameterID(param, idMapping)
	// if err != nil {
	//	return GenParameter{},err
	// }
	var id string
	if len(idMapping) > 0 {
		var ok bool
		id, ok = idMapping[param.In][param.Name]
		if !ok {
			return GenParameter{}, fmt.Errorf(`%s %s, %q has an invalid parameter definition`, b.Method, b.Path, param.Name)
		}
	} else {
		var err error
		id, err = goident.ExtensionNameOrError(param.Extensions, param.Name, b.GenOpts.LanguageOpts.Mangler)
		if err != nil {
			return GenParameter{}, fmt.Errorf(`%s %s, parameter %q: %w`, b.Method, b.Path, param.Name, err)
		}
	}

	res := GenParameter{
		ID:               id,
		GoName:           id,
		Name:             param.Name,
		ModelsPackage:    b.ModelsPackage,
		Path:             fmt.Sprintf("%q", param.Name),
		ValueExpression:  fmt.Sprintf("%s.%s", receiver, id),
		IndexVar:         "i",
		Default:          param.Default,
		HasDefault:       param.Default != nil,
		Description:      trimBOM(param.Description),
		ReceiverName:     receiver,
		CollectionFormat: param.CollectionFormat,
		Child:            child,
		Location:         param.In,
		AllowEmptyValue:  (param.In == "query" || param.In == "formData") && param.AllowEmptyValue,
		Extensions:       maps.Clone(param.Extensions),
	}

	// res.CustomTag, err = b.inferCustomTag(param)
	// if err != nil { ...}
	if goCustomTag, ok := param.Extensions["x-go-custom-tag"]; ok {
		customTag, ok := goCustomTag.(string)
		if !ok {
			return GenParameter{}, fmt.Errorf(`%s %s, parameter %q: "x-go-custom-tag" field must be a string, not a %T`,
				b.Method, b.Path, param.Name, goCustomTag)
		}

		res.CustomTag = customTag
	}

	if param.In == "body" {
		// Process parameters declared in body (i.e. have a Schema)
		res.Required = param.Required
		if err := b.MakeBodyParameter(&res, resolver, param.Schema); err != nil {
			return GenParameter{}, err
		}
	} else {
		// Process parameters declared in other inputs: path, query, header (SimpleSchema)
		res.resolvedType = b.simpleResolvedType(param.Type, param.Format, param.Items, &param.CommonValidations)
		res.sharedValidations = sharedValidations{
			Required:          param.Required,
			SchemaValidations: param.Validations(),
		}
		b.bindValidationConstants(&res.sharedValidations, b.validationConstPrefix(b.Name, res.GoName), res.GoType, res.resolvedType)

		res.ZeroValue = res.Zero()

		hasChildValidations := false
		if param.Items != nil {
			// Follow Items definition for array parameters
			itemsName, varName := b.itemNames(parameterKey(param.In, param.Name), param.Name, id, param.Extensions)
			pi, err := b.MakeParameterItem(receiver, itemsName+" "+res.IndexVar, res.IndexVar+"i", "fmt.Sprintf(\"%s.%v\", "+res.Path+", "+res.IndexVar+")", varName, param.In, resolver, param.Items, nil)
			if err != nil {
				return GenParameter{}, err
			}
			res.Child = &pi
			// Propagates HasValidations from child array
			hasChildValidations = pi.HasValidations
		}
		// An optional parameter is a pointer: nil when the request leaves it out. With allowEmptyValue,
		// a non-nil pointer to "" tells a parameter sent empty from a missing one.
		res.IsNullable = !param.Required
		res.HasValidations, res.HasSliceValidations = b.HasValidations(param.CommonValidations, res.resolvedType)
		res.HasValidations = res.HasValidations || hasChildValidations
		res.IsEnumCI = b.GenOpts.AllowEnumCI || hasEnumCI(param.Extensions)
	}

	// Select codegen strategy for body param validation
	res.Converter = stringConverters[res.GoType]
	res.Formatter = stringFormatters[res.GoType]
	b.setBodyParamValidation(&res)
	b.bindBodyValidationConstants(&res)

	// after the converters, which an enum type does not have: planning may give the parameter one
	if param.In != "body" && b.GenOpts.LanguageOpts != nil && b.GenOpts.LanguageOpts.Mangler != nil {
		planParameterEnums(b.GenOpts.LanguageOpts.Mangler, b.GenOpts.diagnostics, b.GenOpts.WantsEnumTypes, b.Name,
			pointerTo("paths", b.Path, strings.ToLower(b.Method)), &res)
	}

	return res, nil
}

// MakeBodyParameter constructs a body parameter schema.
func (b *codeGenOpBuilder) MakeBodyParameter(res *GenParameter, resolver *typeResolver, sch *spec.Schema) error {
	mangle := b.GenOpts.LanguageOpts.Mangler.GoName
	// resolve schema model
	schema, ers := b.buildOperationSchema(res.Path, b.Operation.ID+"ParamsBody", mangle(b.Operation.ID+" Body"), res.ReceiverName, res.IndexVar, sch, resolver, true)
	if ers != nil {
		return ers
	}
	res.Schema = &schema
	res.Schema.Required = res.Required // Required in body is managed independently from validations

	// build Child items for nested slices and maps
	var items *GenItems
	res.KeyVar = "k"
	res.Schema.KeyVar = "k"
	switch {
	case schema.IsMap && !schema.IsInterface:
		items = b.MakeBodyParameterItemsAndMaps(res, res.Schema.AdditionalProperties)
	case schema.IsArray:
		items = b.MakeBodyParameterItemsAndMaps(res, res.Schema.Items)
	default:
		items = new(GenItems)
	}

	// templates assume at least one .Child != nil
	res.Child = items
	schema.HasValidations = schema.HasValidations || items.HasValidations
	res.resolvedType = schema.resolvedType

	// simple and schema views share the same validations
	res.sharedValidations = schema.sharedValidations
	res.ZeroValue = schema.Zero()

	if hasUntypedEnum(res.Schema) && res.Schema.UntypedEnumValidator == "" && b.GenOpts.LanguageOpts != nil {
		planBodyEnum(b.GenOpts.LanguageOpts.Mangler, b.GenOpts.diagnostics, b.Name,
			pointerTo("paths", b.Path, strings.ToLower(b.Method)), res)
	}

	return nil
}

// MakeBodyParameterItemsAndMaps clones the .Items schema structure (resp. .AdditionalProperties) as a .GenItems structure
// for compatibility with simple param templates.
//
// Constructed children assume simple structures: any complex object is assumed to be resolved by a model or extra schema definition.
//
//nolint:gocognit // maitainers: refactor
func (b *codeGenOpBuilder) MakeBodyParameterItemsAndMaps(res *GenParameter, it *GenSchema) *GenItems {
	mangler := b.GenOpts.LanguageOpts.Mangler
	items := new(GenItems)

	if it != nil {
		var prev *GenItems
		next := items
		if res.Schema.IsArray {
			next.Path = "fmt.Sprintf(\"%s.%v\", " + res.Path + ", " + res.IndexVar + ")"
		} else if res.Schema.IsMap {
			next.Path = "fmt.Sprintf(\"%s.%v\", " + res.Path + ", " + res.KeyVar + ")"
		}

		next.Name = res.Name + " " + res.Schema.IndexVar
		next.IndexVar = res.Schema.IndexVar + "i"
		next.KeyVar = res.Schema.KeyVar + "k"
		next.ValueExpression = itemVarName(mangler, res.Name)

		for it != nil {
			next.Location = body
			next.resolvedType = it.resolvedType
			next.sharedValidations = it.sharedValidations
			next.Formatter = stringFormatters[it.SwaggerFormat]
			next.Converter = stringConverters[res.GoType]
			next.Parent = prev
			next.IsCustomFormatter = it.IsFormatType() && !it.IsStream

			// special instruction to avoid using CollectionFormat for body params
			next.SkipParse = true

			if prev != nil {
				if prev.IsArray {
					next.Path = "fmt.Sprintf(\"%s.%v\", " + prev.Path + ", " + prev.IndexVar + ")"
				} else if prev.IsMap {
					next.Path = "fmt.Sprintf(\"%s.%v\", " + prev.Path + ", " + prev.KeyVar + ")"
				}
				next.Name = prev.Name + prev.IndexVar
				next.IndexVar = prev.IndexVar + "i"
				next.KeyVar = prev.KeyVar + "k"
				next.ValueExpression = prev.ValueExpression + "I"
				prev.Child = next
			}

			// found a complex or aliased thing
			// hide details from the aliased type and stop recursing
			if next.IsAliased || next.IsComplexObject || isPrimitiveModel(&next.resolvedType) {
				next.IsArray = false
				next.IsMap = false
				next.IsCustomFormatter = false
				next.IsComplexObject = true
				next.IsAliased = true
				break
			}
			if next.IsInterface || next.IsStream || next.IsBase64 || next.IsBinary {
				next.HasValidations = false
			}
			next.NeedsIndex = next.HasValidations || next.Converter != "" || (next.IsCustomFormatter && !next.SkipParse)
			prev = next
			next = new(GenItems)

			switch {
			case it.Items != nil:
				it = it.Items
			case it.AdditionalProperties != nil:
				it = it.AdditionalProperties
			default:
				it = nil
			}
		}

		// propagate HasValidations
		var propag func(child *GenItems) (bool, bool)
		propag = func(child *GenItems) (bool, bool) {
			if child == nil {
				return false, false
			}
			cValidations, cIndex := propag(child.Child)
			child.HasValidations = child.HasValidations || cValidations
			child.NeedsIndex = child.HasValidations || child.Converter != "" || (child.IsCustomFormatter && !child.SkipParse) || cIndex
			return child.HasValidations, child.NeedsIndex
		}
		items.HasValidations, items.NeedsIndex = propag(items)

		// resolve nullability conflicts when declaring body as a map of array of an anonymous complex object
		// (e.g. refer to an extra schema type, which is nullable, but not rendered as a pointer in arrays or maps)
		// Rule: outer type rules (with IsMapNullOverride), inner types are fixed
		var fixNullable func(child *GenItems) string
		fixNullable = func(child *GenItems) string {
			if !child.IsArray && !child.IsMap {
				if child.IsComplexObject && !isPrimitiveModel(&child.resolvedType) { // a nullable primitive model is a pointer
					return child.GoType
				}
				return ""
			}
			if innerType := fixNullable(child.Child); innerType != "" {
				if child.IsMapNullOverride && child.IsArray {
					child.GoType = "[]" + innerType
					return child.GoType
				}
			}
			return ""
		}
		fixNullable(items)
	}

	return items
}

// itemNames returns the names for the items of an array parameter or header: the name their enum constants derive from,
// and their variable name.
//
// Both derive from name, its name in the spec. A member that was renamed uses its Go name for the variable, which is
// local. It uses it for the constants, which are exported, only when it got a number: another member has the same names.
func (b *codeGenOpBuilder) itemNames(member, name, goName string, ext spec.Extensions) (itemsName, varName string) {
	mangler := b.GenOpts.LanguageOpts.Mangler
	itemsName, varName = name, itemVarName(mangler, name)
	if goName != goident.ExtensionName(ext, name, mangler) {
		varName = itemVarName(mangler, goName)
	}
	if b.numbered[member] {
		itemsName = goName
	}

	return itemsName, varName
}

// simpleResolvedType resolves the type of a header, of a parameter outside the body, or of their items.
func (b *codeGenOpBuilder) simpleResolvedType(tn, format string, items *spec.Items, v *spec.CommonValidations) resolvedType {
	resolved := simpleResolvedType(b.GenOpts.diagnostics, goFormats{registry: b.GenOpts.formatRegistry()}, tn, format, items, v)
	importFormat(b.Imports, resolved.goFormat)

	return resolved
}

// applyGeneratorSettings inherits the generator settings into the operation builder.
func (b *codeGenOpBuilder) applyGeneratorSettings(o *operationGenerator) {
	b.ModelsPackage = o.ModelsPackage
	b.Principal = pkgnames.PrincipalAlias(o.GenOpts.Principal)
	b.Target = o.Target
	b.DefaultScheme = o.DefaultScheme
	b.Doc = o.Doc
	b.PristineDefs = o.Doc.Pristine()
	b.Analyzed = o.Analyzed
	b.BasePath = o.BasePath
	b.GenOpts = o.GenOpts
	b.Name = o.Name
	b.Operation = o.Operation
	b.Method = o.Method
	b.Path = o.Path
	b.IncludeValidator = o.IncludeValidator
	b.APIPackage = o.APIPackage // defaults to main operations package
	b.DefaultProduces = o.DefaultProduces
	b.DefaultConsumes = o.DefaultConsumes
	b.Authed = len(o.Analyzed.SecurityRequirementsFor(&o.Operation)) > 0
	b.Security = o.Analyzed.SecurityRequirementsFor(&o.Operation)
	b.SecurityDefinitions = o.Analyzed.SecurityDefinitionsFor(&o.Operation)
	b.RootAPIPackage = o.GenOpts.LanguageOpts.ManglePackageName(o.ServerPackage, defaultServerTarget)
}

// paramMappings yields a map of safe parameter names for an operation.
func (b *codeGenOpBuilder) paramMappings(params map[string]spec.Parameter) (map[string]map[string]string, string, string, error) {
	idMapping := map[string]map[string]string{
		"query":    make(map[string]string, len(params)),
		"path":     make(map[string]string, len(params)),
		"formData": make(map[string]string, len(params)),
		"header":   make(map[string]string, len(params)),
		"body":     make(map[string]string, len(params)),
	}

	// In order to avoid unstable generation, adopt same naming convention
	// for all parameters with same name across locations.
	mangler := b.GenOpts.LanguageOpts.Mangler

	seenIDs := make(map[string]any, len(params))
	for id, p := range params {
		// guard against possible validation failures and/or skipped issues
		if _, found := idMapping[p.In]; !found {
			b.GenOpts.diagnostics.reportf(SeverityWarning, CodeInvalidParameter, pointerTo("paths", b.Path, strings.ToLower(b.Method)),
				`parameter %q has an invalid "in": %q. Skipped`, p.Name, p.In)
			continue
		}
		if p.Name == "" {
			b.GenOpts.diagnostics.reportf(SeverityWarning, CodeInvalidParameter, pointerTo("paths", b.Path, strings.ToLower(b.Method)),
				`parameter in %q has no name. Skipped`, p.In)
			continue
		}

		if val, ok := seenIDs[p.Name]; ok {
			previous, ok := val.(struct{ id, in string })
			if !ok {
				panic(fmt.Errorf("internal error: invalid paramMapping: got %T", val))
			}

			prevParam := params[previous.id]

			goID, err := goident.ExtensionNameOrError(p.Extensions, id, mangler)
			if err != nil {
				return nil, "", "", fmt.Errorf("%s %s, parameter %q: %w", b.Method, b.Path, p.Name, err)
			}
			prevGoID, err := goident.ExtensionNameOrError(prevParam.Extensions, previous.id, mangler)
			if err != nil {
				return nil, "", "", fmt.Errorf("%s %s, parameter %q: %w", b.Method, b.Path, prevParam.Name, err)
			}

			unique, _ := goident.ExtensionNameOrError(p.Extensions, p.Name, mangler) // checked: the extension is valid
			b.reportParameterRenamed(p.Name, p.In, unique, goID, previous.in)
			b.reportParameterRenamed(prevParam.Name, previous.in, idMapping[previous.in][prevParam.Name], prevGoID, p.In)

			idMapping[p.In][p.Name] = goID
			// rewrite the previously found one
			idMapping[previous.in][p.Name] = prevGoID
		} else {
			goID, err := goident.ExtensionNameOrError(p.Extensions, p.Name, mangler)
			if err != nil {
				return nil, "", "", fmt.Errorf("%s %s, parameter %q: %w", b.Method, b.Path, p.Name, err)
			}
			idMapping[p.In][p.Name] = goID
		}
		seenIDs[strings.ToLower(idMapping[p.In][p.Name])] = struct{ id, in string }{id: id, in: p.In}
	}

	if err := b.resolveParameterNames(params, idMapping); err != nil {
		return nil, "", "", err
	}

	// pick a deconflicted private name for timeout for this operation
	timeoutName := rename(timeoutVarNamePreferences)(seenIDs, timeoutVarNamePreferences[0], 0)
	ctxName := rename(contextVarNamePreferences)(seenIDs, contextVarNamePreferences[0], 0)
	b.reportFieldRenamed(timeoutVarNamePreferences[0], timeoutName)
	b.reportFieldRenamed(contextVarNamePreferences[0], ctxName)

	return idMapping, timeoutName, ctxName, nil
}

// reportParameterRenamed reports the Go name given to parameter name in location in, to tell it from the parameter
// with the same name in location other. The hint names the parameter only once, when its name changes.
func (b *codeGenOpBuilder) reportParameterRenamed(name, in, before, after, other string) {
	if after == before {
		return
	}

	b.GenOpts.diagnostics.reportf(SeverityHint, CodeParameterRenamed, pointerTo("paths", b.Path, strings.ToLower(b.Method)),
		"parameter %q in %s is named %s: a parameter in %s has the same name", name, in, after, other)
}

// reportFieldRenamed reports the name given to a field of the parameters struct, when a parameter takes the preferred
// one.
func (b *codeGenOpBuilder) reportFieldRenamed(preferred, name string) {
	if name == preferred {
		return
	}

	b.GenOpts.diagnostics.reportf(SeverityHint, CodeParameterRenamed, pointerTo("paths", b.Path, strings.ToLower(b.Method)),
		"the %s field of the parameters is named %s: a parameter is named %s", preferred, name, preferred)
}

func (b *codeGenOpBuilder) setBodyParamValidation(p *GenParameter) {
	// Determine validation strategy for body param.
	//
	// Here are the distinct strategies:
	// - the body parameter is a model object => delegates
	// - the body parameter is an array of model objects => carry on slice validations, then iterate and delegate
	// - the body parameter is a map of model objects => iterate and delegate
	// - the body parameter is an array of simple objects (including maps)
	// - the body parameter is a map of simple objects (including arrays)
	if !p.IsBodyParam() {
		return
	}

	var hasSimpleBodyParams, hasSimpleBodyItems, hasSimpleBodyMap, hasModelBodyParams, hasModelBodyItems, hasModelBodyMap bool
	s := p.Schema
	if s != nil {
		doNot := s.IsInterface || s.IsStream || s.IsBase64 || s.IsBinary
		isModel := func(t *GenSchema) bool {
			return t.IsComplexObject || t.IsAliased || isPrimitiveModel(&t.resolvedType)
		}

		hasSimpleBodyParams = !isModel(s) && !doNot
		hasModelBodyParams = isModel(s) && !doNot

		if s.IsArray && s.Items != nil {
			it := s.Items
			doNot = it.IsInterface || it.IsStream || it.IsBase64 || it.IsBinary
			hasSimpleBodyItems = !isModel(it) && !doNot
			hasModelBodyItems = isModel(it) && !doNot
		}
		if s.IsMap && s.AdditionalProperties != nil {
			it := s.AdditionalProperties
			hasSimpleBodyMap = !isModel(it) && !doNot
			hasModelBodyMap = !hasSimpleBodyMap && !doNot
		}
	}
	// set validation strategy for body param
	p.HasSimpleBodyParams = hasSimpleBodyParams
	p.HasSimpleBodyItems = hasSimpleBodyItems
	p.HasModelBodyParams = hasModelBodyParams
	p.HasModelBodyItems = hasModelBodyItems
	p.HasModelBodyMap = hasModelBodyMap
	p.HasSimpleBodyMap = hasSimpleBodyMap
}

// isPrimitiveModel returns true for a $ref to a primitive definition, such as models.N with type N int64: its
// Validate method checks the value.
func isPrimitiveModel(t *resolvedType) bool {
	_, isPrimitive := primitives[t.GoType]

	return t.IsPrimitive && !isPrimitive && !t.IsFormatType()
}

// makeSecuritySchemes produces a sorted list of security schemes for this operation.
func (b *codeGenOpBuilder) makeSecuritySchemes(receiver string) (GenSecuritySchemes, error) {
	goNames, err := securitySchemeNames(b.GenOpts, b.Analyzed, b.Doc.Spec().SecurityDefinitions)
	if err != nil {
		return nil, err
	}

	return gatherSecuritySchemes(b.SecurityDefinitions, goNames, b.Name, b.Principal, receiver, pkgnames.PrincipalIsNullable(b.GenOpts.Principal, b.GenOpts.PrincipalCustomIface))
}

// makeSecurityRequirements produces a sorted list of security requirements for this operation.
// As for current, these requirements are not used by codegen (sec. requirement is determined at runtime).
// We keep the order of the slice from the original spec, but sort the inner slice which comes from a map,
// as well as the map of scopes.
func (b *codeGenOpBuilder) makeSecurityRequirements(_ string) []GenSecurityRequirements {
	if b.Security == nil {
		// nil (default requirement) is different than [] (no requirement)
		return nil
	}

	securityRequirements := make([]GenSecurityRequirements, 0, len(b.Security))
	for _, req := range b.Security {
		jointReq := make(GenSecurityRequirements, 0, len(req))
		for _, j := range req {
			scopes := j.Scopes
			sort.Strings(scopes)
			jointReq = append(jointReq, GenSecurityRequirement{
				Name:   j.Name,
				Scopes: scopes,
			})
		}

		// sort joint requirements (come from a map in spec)
		sort.Sort(jointReq)
		securityRequirements = append(securityRequirements, jointReq)
	}

	return securityRequirements
}

// cloneSchema returns a deep copy of a schema.
func (b *codeGenOpBuilder) cloneSchema(schema *spec.Schema) *spec.Schema {
	savedSchema := &spec.Schema{}
	schemaRep, err := json.Marshal(schema)
	if err != nil {
		panic(fmt.Errorf("internal error: cannot json marshal a schema: %w", err))
	}

	err = json.Unmarshal(schemaRep, savedSchema)
	if err != nil {
		panic(fmt.Errorf("internal error: cannot json unmarshal a schema: %w", err))
	}

	return savedSchema
}

// saveResolveContext keeps a copy of known definitions and schema to properly roll back on a makeGenSchema() call
// This uses a deep clone the spec document to construct a type resolver which knows about definitions when the making of this operation started,
// and only these definitions. We are not interested in the "original spec", but in the already transformed spec.
func (b *codeGenOpBuilder) saveResolveContext(resolver *typeResolver, schema *spec.Schema) (*typeResolver, *spec.Schema) {
	rslv := newTypeResolver(
		b.GenOpts.LanguageOpts.ManglePackageName(resolver.ModelsPackage, defaultModelsTarget),
		b.PristineDefs,
		b.GenOpts,
	)

	return rslv, b.cloneSchema(schema)
}

// liftExtraSchemas constructs the schema for an anonymous construct with some ExtraSchemas.
//
// When some ExtraSchemas are produced from something else than a definition,
// this indicates we are not running in fully flattened mode and we need to render
// these ExtraSchemas in the operation's package.
// We need to rebuild the schema with a new type resolver to reflect this change in the
// models package.
func (b *codeGenOpBuilder) liftExtraSchemas(resolver, rslv *typeResolver, bs *spec.Schema, sc *schemaGenContext) (schema *GenSchema, err error) {
	// restore resolving state before previous call to makeGenSchema()
	sc.Schema = *bs

	pg := sc.shallowClone()
	pkg := b.GenOpts.LanguageOpts.ManglePackageName(resolver.ModelsPackage, defaultModelsTarget)

	// make a resolver for current package (i.e. operations)
	pg.TypeResolver = newTypeResolver(
		"",
		rslv.Doc,
		b.GenOpts,
	).
		withKeepDefinitionsPackage(pkg).
		withDefinitionPackage(b.APIPackageAlias) // all new extra schemas are going to be in api pkg
	pg.ExtraSchemas = make(map[string]GenSchema, len(sc.ExtraSchemas))
	pg.UseContainerInName = true

	// rebuild schema within local package
	if err = pg.makeGenSchema(); err != nil {
		return nil, err
	}

	// lift nested extra schemas (inlined types)
	if b.ExtraSchemas == nil {
		b.ExtraSchemas = make(map[string]GenSchema, len(pg.ExtraSchemas))
	}

	for _, v := range pg.ExtraSchemas {
		vv := v
		if !v.IsStream {
			b.ExtraSchemas[vv.Name] = vv
			maps.Copy(b.Imports, findImports(&vv))
		}
	}

	schema = &pg.GenSchema

	return schema, nil
}

// buildOperationSchema constructs a schema for an operation (for body params or responses).
//
// It determines if the schema is readily available from the models package,
// or if a schema has to be generated in the operations package (i.e. is anonymous).
// Whenever an anonymous schema needs some extra schemas, we also determine if these extras are
// available from models or must be generated alongside the schema in the operations package.
//
// Duplicate extra schemas are pruned later on, when operations grouping in packages (e.g. from tags) takes place.
//
// With streamable set (a body parameter or a response), a binary string schema resolves as a stream: see [isBinaryStream].
func (b *codeGenOpBuilder) buildOperationSchema(schemaPath, containerName, schemaName, receiverName, indexVar string, sch *spec.Schema, resolver *typeResolver, streamable bool) (GenSchema, error) {
	var schema GenSchema

	if sch == nil {
		sch = &spec.Schema{}
	}
	shallowClonedResolver := *resolver
	shallowClonedResolver.ModelsFullPkg = b.DefaultImports[b.ModelsPackage]
	shallowClonedResolver.streamBinary = streamable && isBinaryStream(resolver.Doc.Spec(), sch)
	rslv := &shallowClonedResolver

	pascalize, ok := b.GenOpts.funcMap["pascalize"].(func(string) string)
	if !ok {
		return schema, errors.New("internal error: expected pascalize to be func(string) string")
	}

	jsonify, ok := b.GenOpts.funcMap["json"].(func(any) (string, error))
	if !ok {
		return schema, errors.New("internal error: expected json to be func(any) (string, error)")
	}

	sc := schemaGenContext{
		diagnostics:                b.GenOpts.diagnostics,
		Path:                       schemaPath,
		Name:                       containerName,
		Receiver:                   receiverName,
		ValueExpr:                  receiverName,
		IndexVar:                   indexVar,
		Schema:                     *sch,
		Required:                   false,
		TypeResolver:               rslv,
		Named:                      false,
		IncludeModel:               true,
		IncludeValidator:           b.GenOpts.IncludeValidator,
		WantsEnumTypes:             b.GenOpts.WantsEnumTypes,
		typeName:                   schemaName,
		StrictAdditionalProperties: b.GenOpts.StrictAdditionalProperties,
		ExtraSchemas:               make(map[string]GenSchema),
		StructTags:                 b.GenOpts.StructTags,
		stopOnNameConflict:         b.GenOpts.StopOnNameConflict,
		mangler:                    b.GenOpts.LanguageOpts.Mangler,
		pascalize:                  pascalize,
		jsonify:                    jsonify,
	}

	var (
		br *typeResolver
		bs *spec.Schema
	)

	if sch.Ref.String() == "" {
		// backup the type resolver context
		// (not needed when the schema has a name)
		br, bs = b.saveResolveContext(rslv, sch)
	}

	if err := sc.makeGenSchema(); err != nil {
		return GenSchema{}, err
	}
	maps.Copy(b.Imports, findImports(&sc.GenSchema))

	if sch.Ref.String() == "" && len(sc.ExtraSchemas) > 0 {
		newSchema, err := b.liftExtraSchemas(resolver, br, bs, &sc)
		if err != nil {
			return GenSchema{}, err
		}
		if newSchema != nil {
			schema = *newSchema
		}
	} else {
		schema = sc.GenSchema
	}

	// new schemas will be in api pkg
	schemaPkg := b.APIPackageAlias
	schema.Pkg = schemaPkg

	if !schema.IsAnonymous {
		// we're done with a named schema
		return schema, nil
	}

	// a generated name for anonymous schema
	// maintainers: should also support x-go-name
	hasProperties := len(schema.Properties) > 0
	isAllOf := len(schema.AllOf) > 0
	isInterface := schema.IsInterface
	hasValidations := schema.HasValidations

	// for complex anonymous objects, produce an extra schema
	switch {
	case hasProperties || isAllOf:
		if b.ExtraSchemas == nil {
			b.ExtraSchemas = make(map[string]GenSchema)
		}
		schema.Name = schemaName
		schema.GoName = schemaName
		schema.GoType = schemaName
		schema.IsAnonymous = false
		b.ExtraSchemas[schemaName] = schema

		// constructs new schema to refer to the newly created type
		schema = GenSchema{}
		schema.IsAnonymous = false
		schema.IsComplexObject = true
		schema.SwaggerType = schemaName
		schema.HasValidations = hasValidations
		schema.GoType = schemaName
		schema.Pkg = schemaPkg

		return schema, nil

	case isInterface:
		enum := schema.Enum
		schema = GenSchema{}
		schema.IsAnonymous = false
		schema.IsComplexObject = false
		schema.IsInterface = true
		schema.GoType = iface
		// an enum is the only validation that applies to a value without a type
		schema.Enum = enum
		schema.HasValidations = len(enum) > 0

		return schema, nil

	default:
		return schema, nil
	}
}

// analyze tags for an operation.
func (b *codeGenOpBuilder) analyzeTags() (string, []string, bool) {
	var (
		filter         []string
		tag            string
		hasTagOverride bool
	)
	if b.GenOpts != nil {
		filter = b.GenOpts.Tags
	}

	intersected := intersectTags(pruneEmpty(b.Operation.Tags), filter)
	if !b.GenOpts.SkipTagPackages && len(intersected) > 0 {
		// tag = b.inferTagFromExt(intersected)
		//
		// override generation with: x-go-operation-tag
		tag, hasTagOverride = b.Operation.Extensions.GetString(extensions.GoOperationTag)
		if !hasTagOverride {
			// maintainers: this part should be delegated to some new TagsFor(operation) in go-openapi/analysis
			tag = intersected[0]
			gtags := b.Doc.Spec().Tags
			for _, gtag := range gtags {
				if gtag.Name != tag {
					continue
				}
				//  honor x-go-name in tag
				if name, hasGoName := gtag.Extensions.GetString(extensions.GoName); hasGoName {
					// NOTE: the tag always run through ManglePackageName below
					// (and the returned value likewise feeds package mangling), which neutralises any potential breakout
					// from non-legit values.
					//
					// Tags legitimately carry non-identifier values (e.g. "nr!nasty" -> package "nr_bang_nasty"), so validating
					// as a Go identifier would reject valid specs.
					tag = name
					break
				}

				//  honor x-go-operation-tag in tag
				if name, hasOpName := gtag.Extensions.GetString(extensions.GoOperationTag); hasOpName {
					tag = name
					break
				}
			}
		}
	}

	if tag == b.APIPackage {
		// conflict with "operations" package is handled separately
		tag = pkgnames.RenameOperation(intersected, tag)
	}

	const boundMatchSubExpressions = 2
	if matches := versionedPkgRex.FindStringSubmatch(tag); len(matches) > boundMatchSubExpressions {
		// rename packages like "v1", "v2" ... as they hold a special meaning for go
		tag = "version" + matches[2]
	}

	b.APIPackage = b.GenOpts.LanguageOpts.ManglePackageName(tag, b.APIPackage) // actual package name
	b.APIPackageAlias = b.deconflictTagAlias(intersected)                      // deconflicted import alias

	return tag, intersected, len(filter) == 0 || len(filter) > 0 && len(intersected) > 0
}

func (b *codeGenOpBuilder) deconflictTagAlias(tags []string) string {
	if b.GenOpts == nil || !b.GenOpts.IsClient {
		return pkgnames.DeconflictTag(tags, b.APIPackage)
	}

	lang := b.GenOpts.LanguageOpts

	return pkgnames.DeconflictClientTag(tags, b.APIPackage, b.GenOpts.IncludeCLI,
		lang.ManglePackageName(b.GenOpts.ModelPackage, defaultModelsTarget),
		lang.ManglePackageName(b.GenOpts.ClientPackage, defaultClientTarget),
		lang.ManglePackageName(b.GenOpts.CliPackage, defaultCliTarget),
	)
}

var versionedPkgRex = regexp.MustCompile(`(?i)^(v)([0-9]+)$`)

// paramFlags holds parameters categorized by their location and characteristics.
//
// This is a helper type the codegen operation builder delegates the parameters categorization to.
type paramFlags struct {
	hasQueryParams     bool
	hasFileParams      bool
	hasFormValueParams bool
	hasPathParams      bool
	hasHeaderParams    bool
	hasBodyParams      bool
	hasFormParams      bool
	hasStreamingForm   bool

	// all parameters, then parameters by location type (query, path, header, form-data)
	params, qp, pp, hp, fp GenParameters
	serverParams           GenParameters
	multipartFormName      string
	receiver               string
	builder                *codeGenOpBuilder
	resolver               *typeResolver
	paramMappings          map[string]map[string]string
}

func newParamFlags(builder *codeGenOpBuilder, receiver string, resolver *typeResolver, paramMappings map[string]map[string]string, numParams int) *paramFlags {
	return &paramFlags{
		builder:       builder,
		receiver:      receiver,
		resolver:      resolver,
		paramMappings: paramMappings,
		params:        make(GenParameters, 0, numParams),
		qp:            make(GenParameters, 0, numParams),
		pp:            make(GenParameters, 0, numParams),
		hp:            make(GenParameters, 0, numParams),
		fp:            make(GenParameters, 0, numParams),
	}
}

// handleParameters categorizes the parameters for an operation.
func (f *paramFlags) handleParameters(params map[string]spec.Parameter) error {
	for _, param := range params {
		if err := f.handleParameter(param); err != nil {
			return err
		}
	}

	// make rendering stable across generations.
	f.sortAll()

	// filter out self-managed parameters for server-side generation: optional streaming form-data parameters
	// for which the generated server does only minimal binding.
	if f.hasStreamingForm {
		f.serverParams = filterServerParameters(f.params)
		f.multipartFormName = deconflictMultipartFormName(f.serverParams)
		f.builder.reportFieldRenamed(multipartFormNamePreferences[0], f.multipartFormName)
	} else {
		f.serverParams = f.params
	}

	return nil
}

// handleParameter builds the parameter and categorizes it.
func (f *paramFlags) handleParameter(p spec.Parameter) error {
	p, err := applyGoFile(f.builder.GenOpts.diagnostics, p, f.builder.Method, f.builder.Path)
	if err != nil {
		return err
	}

	cp, err := f.builder.MakeParameter(f.receiver, f.resolver, p, f.paramMappings)
	if err != nil {
		return err
	}

	if cp.IsQueryParam() {
		f.hasQueryParams = true
		f.qp = append(f.qp, cp)
	}

	if cp.IsFormParam() {
		if p.Type == file {
			f.hasFileParams = true
		}
		if p.Type != file {
			f.hasFormValueParams = true
		}
		f.hasFormParams = true
		f.fp = append(f.fp, cp)
	}

	if cp.IsPathParam() {
		f.hasPathParams = true
		f.pp = append(f.pp, cp)
	}

	if cp.IsHeaderParam() {
		f.hasHeaderParams = true
		f.hp = append(f.hp, cp)
	}

	if cp.IsBodyParam() {
		f.hasBodyParams = true
	}

	if !f.hasStreamingForm {
		f.hasStreamingForm, err = hasStreamingFormEnabled(p, f.builder.Method, f.builder.Path)
		if err != nil {
			return err
		}
	}

	f.params = append(f.params, cp)

	return nil
}

// sortAll sorts all parameters so as to produce a stable rendering.
func (f *paramFlags) sortAll() {
	sort.Sort(f.params)
	sort.Sort(f.qp)
	sort.Sort(f.pp)
	sort.Sort(f.hp)
	sort.Sort(f.fp)
}

// responseFlags holds responses categorized by their characteristics (success, streaming, default).
//
// This is a helper type the codegen operation builder delegates the responses categorization to.
type responseFlags struct {
	responses, successResponses []GenResponse
	successResponse             *GenResponse
	defaultResponse             *GenResponse
	hasStreamingResponse        bool
	receiver                    string
	builder                     *codeGenOpBuilder
	resolver                    *typeResolver
}

func newResponseFlags(builder *codeGenOpBuilder, receiver string, resolver *typeResolver) *responseFlags {
	return &responseFlags{
		builder:  builder,
		receiver: receiver,
		resolver: resolver,
	}
}

// makeFallbackDefaultResponse produces a fallback response when nothing is available in the spec.
func (f *responseFlags) makeFallbackDefaultResponse() error {
	defaultResponse, err := f.builder.MakeResponse(f.receiver, f.builder.Name+" default", false, f.resolver, -1, spec.Response{})
	if err != nil {
		return err
	}

	f.defaultResponse = &defaultResponse

	return nil
}

// handleResponses walks the responses in the spec and catagorizes them.
//
// A generated default response may be added when none is provided.
func (f *responseFlags) handleResponses(responses *spec.Responses) error {
	if responses == nil {
		// no response defined - propose a default response whatsoever
		return f.makeFallbackDefaultResponse()
	}

	// sort responses to guarantee stable rendering across generations.
	sorted := sortedResponses(responses.StatusCodeResponses)
	f.responses = make([]GenResponse, 0, len(sorted))
	f.successResponses = make([]GenResponse, 0, len(sorted))

	for _, v := range sorted {
		if err := f.handleResponse(v); err != nil {
			return err
		}
	}

	if responses.Default != nil {
		defaultResponse, err := f.builder.MakeResponse(f.receiver, f.builder.Name+" default", false, f.resolver, -1, *responses.Default)
		if err != nil {
			return err
		}
		f.defaultResponse = &defaultResponse
	} else if len(sorted) == 0 {
		// always render a default response when no responses at all are found.
		//
		// NOTE: a fallback default response is not guaranteed - if there are responses and no default one, then no fallback is added.
		if err := f.makeFallbackDefaultResponse(); err != nil {
			return err
		}
	}

	// spot the first success response.
	for _, resp := range f.successResponses {
		sr := resp
		if sr.IsSuccess {
			f.successResponse = &sr
			break
		}
	}

	// explore responses and determine if at least one is a stream.
	if f.defaultResponse != nil && f.defaultResponse.Schema != nil && f.defaultResponse.Schema.IsStream {
		f.hasStreamingResponse = true
	}

	if !f.hasStreamingResponse {
		for _, sr := range f.successResponses {
			if sr.Schema != nil && sr.Schema.IsStream {
				f.hasStreamingResponse = true
				break
			}
		}

		if !f.hasStreamingResponse {
			for _, r := range f.responses {
				if r.Schema != nil && r.Schema.IsStream {
					f.hasStreamingResponse = true
					break
				}
			}
		}
	}

	return nil
}

func (f *responseFlags) handleResponse(v respSort) error {
	// honor x-go-name in response.
	name, ok := v.Response.Extensions.GetString(extensions.GoName)
	if !ok {
		// look for name of well-known codes.
		name = runtime.Statuses[v.Code]
		if name == "" {
			// non-standard codes deserve some name.
			name = fmt.Sprintf("Status %d", v.Code)
		}
	}

	mangler := f.builder.GenOpts.LanguageOpts.Mangler
	name = mangler.CamelName(f.builder.Name + " " + name)
	const (
		httpStatusCodeDivider = 100
		httpStatusCodeSuccess = 2
	)
	isSuccess := v.Code/httpStatusCodeDivider == httpStatusCodeSuccess
	gr, err := f.builder.MakeResponse(f.receiver, name, isSuccess, f.resolver, v.Code, v.Response)
	if err != nil {
		return err
	}

	if isSuccess {
		f.successResponses = append(f.successResponses, gr)
	}

	f.responses = append(f.responses, gr)

	return nil
}

func (b *codeGenOpBuilder) validationConstPrefix(parts ...string) string {
	if b.GenOpts == nil || b.GenOpts.LanguageOpts == nil || b.GenOpts.LanguageOpts.Mangler == nil {
		return ""
	}

	mangler := b.GenOpts.LanguageOpts.Mangler
	words := make([]string, 0, len(parts))
	for _, part := range parts {
		if part == "" {
			continue
		}
		words = append(words, mangler.HumanName(part))
	}

	return strings.Join(words, " ")
}

// parameterItemConstPrefix names constants for array items of a parameter.
// paramName is "<param> i", and each nested level appends another "i".
func (b *codeGenOpBuilder) parameterItemConstPrefix(paramName string) string {
	fields := strings.Fields(paramName)
	depth := 0
	for len(fields) > 1 && strings.Trim(fields[len(fields)-1], "i") == "" {
		depth++
		fields = fields[:len(fields)-1]
	}
	parts := append([]string{b.Name}, fields...)
	for range depth {
		parts = append(parts, "item")
	}

	return b.validationConstPrefix(parts...)
}

func (b *codeGenOpBuilder) bindValidationConstants(validations *sharedValidations, prefix, goType string, resolved resolvedType) {
	if b.GenOpts == nil || !b.GenOpts.ValidationConstants {
		return
	}
	mangler := b.GenOpts.LanguageOpts.Mangler
	validations.applyValidationConstants(func(kind string) string {
		return unexportedConstant(mangler, prefix, kind)
	}, goType, resolved)
}

// bindBodyValidationConstants names the constants of a body parameter like the ones of any other parameter.
//
// The bounds of a model get none: its Validate method checks them.
func (b *codeGenOpBuilder) bindBodyValidationConstants(p *GenParameter) {
	if !p.IsBodyParam() {
		return
	}

	bind := func(validations *sharedValidations, resolved resolvedType, parts []string) {
		if !p.HasSimpleBodyParams || resolved.IsAliased || resolved.IsComplexObject {
			return // checked by the Validate method of a model
		}

		b.bindValidationConstants(validations, b.validationConstPrefix(parts...), resolved.GoType, resolved)
	}

	parts := []string{b.Name, p.GoName}
	bind(&p.sharedValidations, p.resolvedType, parts)

	isMap := p.IsMap
	for child := p.Child; child != nil; child = child.Child {
		if isMap {
			parts = append(parts, "value")
		} else {
			parts = append(parts, "item")
		}
		bind(&child.sharedValidations, child.resolvedType, parts)
		isMap = child.IsMap
	}
}

// isBinaryStream reports whether sch is a "type": "string", "format": "binary" schema, inline or through local $ref's,
// with no x-go-type on the way.
//
// At the top of a body parameter or a response, such a schema is a stream (io.ReadCloser, or io.Writer for a client
// response). Anywhere else, "format": "binary" is strfmt.Binary. An x-go-type cancels the stream: the type it gives
// is used as is.
func isBinaryStream(root *spec.Swagger, sch *spec.Schema) bool {
	const maxDepth = 32 // guard against a cyclic $ref chain

	for range maxDepth {
		if sch == nil {
			return false
		}
		if _, hasExtType := sch.Extensions[extensions.GoType]; hasExtType {
			return false
		}
		if sch.Ref.String() == "" {
			return sch.Type.Contains(str) && len(sch.Type) == 1 && sch.Format == binary
		}

		next, err := spec.ResolveRef(root, &sch.Ref)
		if err != nil {
			return false
		}
		sch = next
	}

	return false
}

// pathExtensions returns a copy of the vendor extensions of the path item at path.
func pathExtensions(doc *loads.Document, path string) map[string]any {
	if doc == nil || doc.Spec().Paths == nil {
		return nil
	}

	return maps.Clone(doc.Spec().Paths.Paths[path].Extensions)
}
