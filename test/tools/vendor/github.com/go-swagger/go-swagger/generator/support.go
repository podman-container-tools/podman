// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package generator

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"

	"golang.org/x/sync/errgroup"

	"github.com/go-openapi/analysis"
	"github.com/go-openapi/loads"
	"github.com/go-openapi/spec"
	"github.com/go-swagger/go-swagger/generator/internal/extensions"
	"github.com/go-swagger/go-swagger/generator/internal/naming"
	"github.com/go-swagger/go-swagger/generator/internal/pkgnames"
	"github.com/go-swagger/go-swagger/generator/internal/specs"
)

// GenerateServer generates a server application.
//
// It returns an error when two selected operations would get the same route on the server, such as GET /a and GET /a/.
func GenerateServer(name string, modelNames, operationIDs []string, opts *GenOpts) error {
	generator, err := newAppGenerator(name, modelNames, operationIDs, opts)
	if err != nil {
		return err
	}
	if err := generator.checkServerRoutes(operationIDs); err != nil {
		return err
	}
	return opts.finish(generator.Generate())
}

// GenerateSupport generates the supporting files for an API.
//
// It returns an error when two selected operations would get the same route on the server, such as GET /a and GET /a/.
func GenerateSupport(name string, modelNames, operationIDs []string, opts *GenOpts) error {
	generator, err := newAppGenerator(name, modelNames, operationIDs, opts)
	if err != nil {
		return err
	}
	if err := generator.checkServerRoutes(operationIDs); err != nil {
		return err
	}
	return opts.finish(generator.GenerateSupport(nil))
}

type appGenerator struct {
	Name              string
	Receiver          string
	SpecDoc           *loads.Document
	Analyzed          *analysis.Spec
	Package           string
	APIPackage        string
	ModelsPackage     string
	ServerPackage     string
	ClientPackage     string
	OperationsPackage string
	MainPackage       string
	Principal         string
	Models            map[string]spec.Schema
	Operations        map[string]opRef
	Target            string
	DumpData          bool
	DefaultScheme     string
	DefaultProduces   string
	DefaultConsumes   string
	GenOpts           *GenOpts

	// flatSpec holds the flattened spec as JSON, marshaled before any model is built: model generation adds
	// definitions to the spec (e.g. for anonymous structs) in an order that varies from one run to the next.
	flatSpec []byte

	mangler naming.Mangler
}

func newAppGenerator(name string, modelNames, operationIDs []string, opts *GenOpts) (*appGenerator, error) {
	if err := opts.Prepare(); err != nil {
		return nil, err
	}

	specDoc, analyzed, err := analyzeSpec(opts)
	if err != nil {
		return nil, err
	}

	flatSpec, err := marshalFlatSpec(specDoc)
	if err != nil {
		return nil, err
	}
	analyzed = prepareHierarchies(specDoc, analyzed, opts) // the served spec stays as written

	models, err := specs.GatherModels(specDoc, modelNames)
	if err != nil {
		return nil, err
	}

	operations := gatherOperations(opts, analyzed, operationIDs)

	if len(operations) == 0 && !opts.IgnoreOperations {
		return nil, errors.New("no operations were selected")
	}

	opts.Name = appNameOrDefault(opts.LanguageOpts, specDoc, name, defaultServerName)
	mangler := opts.LanguageOpts.Mangler

	if opts.IncludeMain && opts.MainPackage == "" {
		// default target for the generated main
		opts.MainPackage = mangler.CommandName(mainNameOrDefault(opts.LanguageOpts, specDoc, name, defaultServerName) + "-server")
	}

	apiPackage := opts.LanguageOpts.ManglePackagePath(opts.APIPackage, defaultOperationsTarget)

	return &appGenerator{
		Name:              opts.Name,
		Receiver:          "o",
		SpecDoc:           specDoc,
		Analyzed:          analyzed,
		Models:            models,
		Operations:        operations,
		Target:            opts.Target,
		DumpData:          opts.DumpData,
		Package:           opts.LanguageOpts.ManglePackageName(apiPackage, defaultOperationsTarget),
		APIPackage:        apiPackage,
		ModelsPackage:     opts.LanguageOpts.ManglePackagePath(opts.ModelPackage, defaultModelsTarget),
		ServerPackage:     opts.LanguageOpts.ManglePackagePath(opts.ServerPackage, defaultServerTarget),
		ClientPackage:     opts.LanguageOpts.ManglePackagePath(opts.ClientPackage, defaultClientTarget),
		OperationsPackage: filepath.Join(opts.LanguageOpts.ManglePackagePath(opts.ServerPackage, defaultServerTarget), apiPackage),
		Principal:         pkgnames.PrincipalAlias(opts.Principal),
		DefaultScheme:     opts.DefaultScheme,
		DefaultProduces:   opts.DefaultProduces,
		DefaultConsumes:   opts.DefaultConsumes,
		GenOpts:           opts,
		flatSpec:          flatSpec,
		mangler:           mangler,
	}, nil
}

// marshalFlatSpec marshals the flattened spec of doc to indented JSON.
//
// Call it before building models, so the result holds the spec as flattened, without the definitions model
// generation adds.
func marshalFlatSpec(doc *loads.Document) ([]byte, error) {
	return json.MarshalIndent(doc.Spec(), "", "  ")
}

func (a *appGenerator) Generate() error {
	app, err := a.makeCodegenApp()
	if err != nil {
		return err
	}

	if a.DumpData {
		return dumpData(os.Stdout, app)
	}
	limit := max(a.GenOpts.Parallel, 1)

	if a.GenOpts.IncludeModel {
		var genGroup errgroup.Group
		genGroup.SetLimit(limit)

		for _, mod := range app.Models {
			mod.IncludeModel = true
			mod.IncludeValidator = a.GenOpts.IncludeValidator

			genGroup.Go(func() error {
				if err := newRenderer(a.GenOpts).renderDefinition(&mod); err != nil {
					return err
				}

				return nil
			})
		}

		if err := genGroup.Wait(); err != nil {
			return err
		}
	}

	if a.GenOpts.IncludeHandler {
		var genGroup errgroup.Group
		genGroup.SetLimit(limit)

		for _, opg := range app.OperationGroups {
			for _, p := range opg.Operations {
				op := p

				genGroup.Go(func() error {
					if err := newRenderer(a.GenOpts).renderOperation(&op); err != nil {
						return err
					}

					return nil
				})
			}

			if err := genGroup.Wait(); err != nil {
				return err
			}

			// optional OperationGroups templates generation
			if err := newRenderer(a.GenOpts).renderOperationGroup(&opg); err != nil {
				return fmt.Errorf("error while rendering operation group: %w", err)
			}
		}
	}

	if a.GenOpts.IncludeSupport {
		if err := a.GenerateSupport(&app); err != nil {
			return err
		}
	}
	return nil
}

func (a *appGenerator) GenerateSupport(ap *GenApp) error {
	app := ap
	if ap == nil {
		// allows for calling GenerateSupport standalone
		ca, err := a.makeCodegenApp()
		if err != nil {
			return err
		}
		app = &ca
	}

	baseImport, err := a.GenOpts.targetImport()
	if err != nil {
		return errTarget(a.Target, err)
	}

	serverPath := path.Join(baseImport,
		a.GenOpts.LanguageOpts.ManglePackagePath(a.ServerPackage, defaultServerTarget))

	pkgAlias := pkgnames.Deconflict(pkgnames.ImportAlias(serverPath), pkgnames.RenameServer)
	app.DefaultImports[pkgAlias] = serverPath
	app.ServerPackageAlias = pkgAlias

	if a.GenOpts.IncludeCLI { // no need to add this import when there is no CLI
		// add client import for cli generation
		clientPath := path.Join(baseImport,
			a.GenOpts.LanguageOpts.ManglePackagePath(a.ClientPackage, defaultClientTarget))
		clientPkgAlias := pkgnames.ImportAlias(clientPath)
		app.DefaultImports[clientPkgAlias] = clientPath
	}

	return newRenderer(a.GenOpts).renderApplication(app)
}

// checkServerRoutes checks the routes of the server support files: the handler table lives there.
func (a *appGenerator) checkServerRoutes(operationIDs []string) error {
	if a.GenOpts.IsClient || !a.GenOpts.IncludeSupport {
		return nil
	}

	return checkServerRoutes(a.GenOpts, a.Analyzed, operationIDs)
}

func (a *appGenerator) makeSecuritySchemes() (GenSecuritySchemes, error) {
	requiredSecuritySchemes := make(map[string]spec.SecurityScheme, len(a.Analyzed.RequiredSecuritySchemes()))
	for _, scheme := range a.Analyzed.RequiredSecuritySchemes() {
		if req, ok := a.SpecDoc.Spec().SecurityDefinitions[scheme]; ok && req != nil {
			requiredSecuritySchemes[scheme] = *req
		}
	}

	goNames, err := securitySchemeNames(a.GenOpts, a.Analyzed, a.SpecDoc.Spec().SecurityDefinitions)
	if err != nil {
		return nil, err
	}

	return gatherSecuritySchemes(requiredSecuritySchemes, goNames, a.Name, a.Principal, a.Receiver, pkgnames.PrincipalIsNullable(a.GenOpts.Principal, a.GenOpts.PrincipalCustomIface))
}

//nolint:gocognit,gocyclo,cyclop,maintidx // maintainers: refactor
func (a *appGenerator) makeCodegenApp() (GenApp, error) {
	sw := a.SpecDoc.Spec()
	receiver := a.Receiver

	consumes, _ := a.makeConsumes()
	produces, _ := a.makeProduces()
	security, err := a.makeSecuritySchemes()
	if err != nil {
		return GenApp{}, err
	}

	var (
		baseImport     string
		defaultImports map[string]string
	)

	if !a.GenOpts.skipImports {
		// on non-go target, we skip this check on imports
		var err error

		baseImport, err = a.GenOpts.targetImport()
		if err != nil {
			return GenApp{}, errTarget(a.Target, err)
		}

		defaultImports, err = newImportsBuilder(a.GenOpts).defaultImports()
		if err != nil {
			return GenApp{}, err
		}
	} else {
		defaultImports = map[string]string{}
	}

	imports := make(map[string]string, sensibleDefaultMapAlloc)
	registerSerializerImports(imports, consumes)
	registerSerializerImports(imports, produces)
	alias := pkgnames.Deconflict(a.GenOpts.LanguageOpts.ManglePackageName(a.OperationsPackage, defaultOperationsTarget), pkgnames.RenameAPI)
	if !a.GenOpts.IsClient { // we don't want to inject this import for clients
		imports[alias] = path.Join(
			baseImport,
			a.GenOpts.LanguageOpts.ManglePackagePath(a.OperationsPackage, defaultOperationsTarget))
	}

	implAlias := ""
	if a.GenOpts.ImplementationPackage != "" {
		implAlias = pkgnames.Deconflict(a.GenOpts.LanguageOpts.ManglePackageName(a.GenOpts.ImplementationPackage, defaultImplementationTarget), pkgnames.RenameImplementation)
		imports[implAlias] = a.GenOpts.ImplementationPackage
	}

	sharedAnalysis := newModelAnalysis(a.SpecDoc, a.GenOpts)

	genModels := make(GenDefinitions, 0, len(a.Models))
	// in a stable order: the types hoisted from anonymous schemas get unique names in this order
	for _, mn := range slices.Sorted(maps.Keys(a.Models)) {
		m := a.Models[mn]
		model, errDef := makeGenDefinitionWithAnalysis(
			mn,
			a.ModelsPackage,
			m,
			a.SpecDoc,
			a.GenOpts,
			sharedAnalysis,
		)
		if errDef != nil {
			return GenApp{}, fmt.Errorf("error in model %s while planning definitions: %w", mn, errDef)
		}

		if model != nil {
			if !model.External {
				genModels = append(genModels, *model)
			}

			// Copy model imports to operation imports
			// maintainers: should also mangle model pkg aliases
			for alias, pkg := range model.Imports {
				target := a.GenOpts.LanguageOpts.ManglePackageName(alias, "")
				imports[target] = pkg
			}
		}
	}

	a.GenOpts.importCustomFormats(imports)

	if err := pkgnames.EnsureDedupedImports(defaultImports, imports); err != nil {
		return GenApp{}, err
	}

	sort.Sort(genModels)

	modelPtrs := make([]*GenDefinition, len(genModels))
	for i := range genModels {
		modelPtrs[i] = &genModels[i]
	}
	if err := checkModelNames(a.GenOpts.StopOnNameConflict, a.GenOpts.diagnostics, a.GenOpts.ModelPackage, modelPtrs); err != nil {
		return GenApp{}, err
	}

	genOps := make(GenOperations, 0, len(a.Operations))
	consumesIndex := make(map[string][]string)
	producesIndex := make(map[string][]string)
	pristineDoc := a.SpecDoc.Pristine()

	for operationName, opp := range a.Operations {
		o := opp.Op
		o.ID = operationName

		bldr := codeGenOpBuilder{
			ModelsPackage:    a.ModelsPackage,
			Principal:        pkgnames.PrincipalAlias(a.GenOpts.Principal),
			Target:           a.Target,
			DefaultImports:   defaultImports,
			Imports:          imports,
			DefaultScheme:    a.DefaultScheme,
			Doc:              a.SpecDoc,
			PristineDefs:     pristineDoc,
			Analyzed:         a.Analyzed,
			BasePath:         a.SpecDoc.BasePath(),
			GenOpts:          a.GenOpts,
			Name:             operationName,
			Operation:        *o,
			Method:           opp.Method,
			Path:             opp.Path,
			IncludeValidator: a.GenOpts.IncludeValidator,
			APIPackage:       a.APIPackage, // defaults to main operations package
			DefaultProduces:  a.DefaultProduces,
			DefaultConsumes:  a.DefaultConsumes,
		}

		tag, tags, ok := bldr.analyzeTags()
		if !ok {
			continue // operation filtered according to CLI params
		}

		bldr.Authed = len(a.Analyzed.SecurityRequirementsFor(o)) > 0
		bldr.Security = a.Analyzed.SecurityRequirementsFor(o)
		bldr.SecurityDefinitions = a.Analyzed.SecurityDefinitionsFor(o)
		bldr.RootAPIPackage = a.GenOpts.LanguageOpts.ManglePackageName(a.ServerPackage, defaultServerTarget)

		st := o.Tags
		if a.GenOpts != nil {
			st = a.GenOpts.Tags
		}
		intersected := intersectTags(o.Tags, st)
		if len(st) > 0 && len(intersected) == 0 {
			continue
		}

		op, errOpe := bldr.MakeOperation()
		if errOpe != nil {
			return GenApp{}, errOpe
		}

		op.ReceiverName = receiver
		op.Tags = tags // ordered tags for this operation, possibly filtered by CLI params
		if _, overridden := o.Extensions[extensions.GoOperationTag]; !overridden && !a.GenOpts.SkipTagPackages && len(tags) > 0 {
			op.specTag = tags[0] // analyzeTags names the package after this tag
		}

		allConsumes := pruneEmpty(op.ConsumesMediaTypes)
		if bldr.DefaultConsumes != "" {
			allConsumes = append(allConsumes, bldr.DefaultConsumes)
		}
		consumesIndex[bldr.Name] = allConsumes

		allProduces := pruneEmpty(op.ProducesMediaTypes)
		if bldr.DefaultProduces != "" {
			allProduces = append(allProduces, bldr.DefaultProduces)
		}
		producesIndex[bldr.Name] = allProduces

		if !a.GenOpts.SkipTagPackages && tag != "" {
			importPath := filepath.ToSlash(
				path.Join(
					baseImport,
					a.GenOpts.LanguageOpts.ManglePackagePath(a.OperationsPackage, defaultOperationsTarget),
					a.GenOpts.LanguageOpts.ManglePackageName(bldr.APIPackage, defaultOperationsTarget),
				))

			// check for possible conflicts that requires import aliasing
			pth, aliasUsed := defaultImports[bldr.APIPackageAlias]
			if (a.GenOpts.IsClient && bldr.APIPackageAlias == a.GenOpts.ClientPackage) || // we don't want import to shadow the current package
				(a.GenOpts.IncludeCLI && bldr.APIPackageAlias == a.GenOpts.CliPackage) ||
				(aliasUsed && pth != importPath) { // was already imported with a different target
				op.PackageAlias = pkgnames.RenameOperation(tags, bldr.APIPackageAlias)
				bldr.APIPackageAlias = op.PackageAlias
			}
			defaultImports[bldr.APIPackageAlias] = importPath
		}

		genOps = append(genOps, op)
	}
	aliasTagPackages(genOps, defaultImports, imports)
	sort.Sort(genOps)

	opsGroupedByPackage := make(map[string]GenOperations, len(genOps))
	for _, operation := range genOps {
		opsGroupedByPackage[operation.PackageAlias] = append(opsGroupedByPackage[operation.PackageAlias], operation)
	}

	opGroups := make(GenOperationGroups, 0, len(opsGroupedByPackage))
	const sensibleConsumesAlloc = 2

	for k, v := range opsGroupedByPackage {
		sort.Sort(v)

		consumesInGroup := make([]string, 0, sensibleConsumesAlloc)
		producesInGroup := make([]string, 0, sensibleConsumesAlloc)

		// trim duplicate extra schemas within the same package
		vv := make(GenOperations, 0, len(v))
		seenExtraSchema := make(map[string]bool)
		for _, op := range v {
			uniqueExtraSchemas := make(GenSchemaList, 0, len(op.ExtraSchemas))
			for _, xs := range op.ExtraSchemas {
				if _, alreadyThere := seenExtraSchema[xs.Name]; !alreadyThere {
					seenExtraSchema[xs.Name] = true
					uniqueExtraSchemas = append(uniqueExtraSchemas, xs)
				}
			}
			op.ExtraSchemas = uniqueExtraSchemas
			vv = append(vv, op)

			consumesInGroup = append(consumesInGroup, consumesIndex[op.Name]...)
			producesInGroup = append(producesInGroup, producesIndex[op.Name]...)
		}
		slices.Sort(consumesInGroup)
		consumesInGroup = slices.Compact(consumesInGroup)
		slices.Sort(producesInGroup)
		producesInGroup = slices.Compact(producesInGroup)

		var pkg string
		if len(vv) > 0 {
			pkg = vv[0].Package
		} else {
			pkg = k
		}

		opGroup := GenOperationGroup{
			GenCommon: GenCommon{
				Copyright:        a.GenOpts.Copyright,
				TargetImportPath: baseImport,
			},
			Name:           pkg,
			PackageAlias:   k,
			Operations:     vv,
			DefaultImports: defaultImports,
			Imports:        imports,
			RootPackage:    a.APIPackage,
			GenOpts:        a.GenOpts,
			Extensions:     tagExtensions(sw.Tags, vv),
		}

		if a.GenOpts.IsClient {
			// generating extra options to switch media type in client
			if len(consumesInGroup) > 1 || len(producesInGroup) > 1 {
				options := &GenClientOptions{
					ProducesMediaTypes: producesInGroup,
					ConsumesMediaTypes: consumesInGroup,
				}
				opGroup.ClientOptions = options
			}
		}
		opGroups = append(opGroups, opGroup)
	}
	sort.Sort(opGroups)

	for _, opGroup := range opGroups {
		if err := checkOperationNames(a.GenOpts.StopOnNameConflict, a.GenOpts.diagnostics, a.GenOpts.LanguageOpts.Mangler,
			opGroup.Name, opGroup.Operations); err != nil {
			return GenApp{}, err
		}
	}

	var collectedSchemes, extraSchemes []string
	for _, op := range genOps {
		collectedSchemes = append(collectedSchemes, op.Schemes...)
		extraSchemes = append(extraSchemes, op.ExtraSchemes...)
	}
	slices.Sort(collectedSchemes)
	collectedSchemes = slices.Compact(collectedSchemes)
	slices.Sort(extraSchemes)
	extraSchemes = slices.Compact(extraSchemes)

	host := "localhost"
	if sw.Host != "" {
		host = sw.Host
	}

	basePath := "/"
	if sw.BasePath != "" {
		basePath = sw.BasePath
	}

	return GenApp{
		GenCommon: GenCommon{
			Copyright:        a.GenOpts.Copyright,
			TargetImportPath: baseImport,
		},
		APIPackage:                 a.GenOpts.LanguageOpts.ManglePackageName(a.ServerPackage, defaultServerTarget),
		APIPackageAlias:            alias,
		ImplementationPackageAlias: implAlias,
		Package:                    a.Package,
		ReceiverName:               receiver,
		Name:                       a.Name,
		Host:                       host,
		BasePath:                   basePath,
		Schemes:                    schemeOrDefault(collectedSchemes, a.DefaultScheme),
		ExtraSchemes:               extraSchemes,
		ExternalDocs:               trimExternalDoc(sw.ExternalDocs),
		Tags:                       trimTags(sw.Tags),
		Info:                       trimInfo(sw.Info),
		Consumes:                   consumes,
		Produces:                   produces,
		DefaultConsumes:            a.DefaultConsumes,
		DefaultProduces:            a.DefaultProduces,
		DefaultImports:             defaultImports,
		Imports:                    imports,
		SecurityDefinitions:        security,
		SecurityRequirements:       specs.SecurityRequirements(a.SpecDoc.Spec().Security), // top level securityRequirements
		Models:                     genModels,
		Operations:                 genOps,
		OperationGroups:            opGroups,
		Principal:                  pkgnames.PrincipalAlias(a.GenOpts.Principal),
		SwaggerJSON:                string(a.flatSpec),
		ExcludeSpec:                a.GenOpts.ExcludeSpec,
		GenOpts:                    a.GenOpts,
		Extensions:                 maps.Clone(sw.Extensions),

		PrincipalIsNullable: pkgnames.PrincipalIsNullable(a.GenOpts.Principal, a.GenOpts.PrincipalCustomIface),
	}, nil
}

// tagExtensions returns a copy of the vendor extensions of the spec tag that names a group of operations.
// When several tags lead to the same package, the first operation of the group decides.
func tagExtensions(tags []spec.Tag, ops GenOperations) map[string]any {
	if len(ops) == 0 || ops[0].specTag == "" {
		return nil
	}

	for _, tag := range tags {
		if tag.Name == ops[0].specTag {
			return maps.Clone(tag.Extensions)
		}
	}

	return nil
}

func trimExternalDoc(in *spec.ExternalDocumentation) *spec.ExternalDocumentation {
	if in == nil {
		return nil
	}

	return &spec.ExternalDocumentation{
		URL:         in.URL,
		Description: trimBOM(in.Description),
	}
}

func trimInfo(in *spec.Info) *spec.Info {
	if in == nil {
		return nil
	}

	return &spec.Info{
		InfoProps: spec.InfoProps{
			Contact:        in.Contact,
			Title:          trimBOM(in.Title),
			Description:    trimBOM(in.Description),
			TermsOfService: trimBOM(in.TermsOfService),
			License:        in.License,
			Version:        in.Version,
		},
		VendorExtensible: in.VendorExtensible,
	}
}

func trimTags(in []spec.Tag) []spec.Tag {
	if in == nil {
		return nil
	}

	tags := make([]spec.Tag, 0, len(in))

	for _, tag := range in {
		tags = append(tags, spec.Tag{
			VendorExtensible: tag.VendorExtensible,
			TagProps: spec.TagProps{
				Name:         tag.Name,
				Description:  trimBOM(tag.Description),
				ExternalDocs: trimExternalDoc(tag.ExternalDocs),
			},
		})
	}

	return tags
}
