// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package generator

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/sync/errgroup"

	"github.com/go-openapi/analysis"
	"github.com/go-openapi/loads"
	"github.com/go-openapi/spec"
	"github.com/go-openapi/swag/jsonutils"
	"github.com/go-swagger/go-swagger/generator/internal/extensions"
	"github.com/go-swagger/go-swagger/generator/internal/goident"
	"github.com/go-swagger/go-swagger/generator/internal/naming"
	"github.com/go-swagger/go-swagger/generator/internal/pkgnames"
)

const (
	asMethod = "()"

	// tupleElementPrefix starts the names of the properties that hold the elements of an inline tuple: P0, P1...
	tupleElementPrefix = "P"
)

/*
Rewrite specification document first:

* anonymous objects
* tuples
* extensible objects (properties + additionalProperties)
* AllOfs when they match the rewrite criteria (not a nullable allOf)

Find string enums and generate specialized idiomatic enum with them

Every action that happens tracks the path which is a linked list of refs

*/

// GenerateModels generates all model files for some schema definitions.
func GenerateModels(modelNames []string, opts *GenOpts) error {
	// overide any default or incompatible options setting
	opts.IncludeModel = true
	opts.IgnoreOperations = true
	opts.ExistingModels = ""
	opts.IncludeHandler = false
	opts.IncludeMain = false
	opts.IncludeSupport = false
	generator, err := newAppGenerator("", modelNames, nil, opts)
	if err != nil {
		return err
	}

	return opts.finish(generator.Generate())
}

// GenerateDefinition generates a single model file for some schema definitions.
func GenerateDefinition(modelNames []string, opts *GenOpts) error {
	if err := opts.Prepare(); err != nil {
		return err
	}

	specDoc, _, err := analyzeSpec(opts)
	if err != nil {
		return err
	}

	sharedAnalysis := newModelAnalysis(specDoc, opts) // prepares the hierarchies

	modelNames = pruneEmpty(modelNames)
	if len(modelNames) == 0 {
		modelNames = slices.Sorted(maps.Keys(specDoc.Spec().Definitions))
	}

	// Building a model may add anonymous structs to the shared spec (see makeNewStruct),
	// so models are built one at a time. Only rendering runs in parallel.
	target := filepath.Join(opts.Target, filepath.FromSlash(opts.LanguageOpts.ManglePackagePath(opts.ModelPackage, "")))
	built := make([]*GenDefinition, 0, len(modelNames))
	for _, modelName := range modelNames {
		// lookup schema
		model, ok := specDoc.Spec().Definitions[modelName]
		if !ok {
			return fmt.Errorf("model %q not found in definitions given by %q", modelName, opts.Spec)
		}

		mod, err := makeGenDefinitionWithAnalysis(modelName, target, model, specDoc, opts, sharedAnalysis)
		if err != nil {
			return fmt.Errorf("could not generate definitions for model %s on target %s: %w", modelName, target, err)
		}

		if opts.DumpData {
			if err := dumpDefinition(mod); err != nil {
				return err
			}

			continue
		}

		built = append(built, mod)
	}

	if err := checkModelNames(opts.StopOnNameConflict, opts.diagnostics, opts.ModelPackage, built); err != nil {
		return err
	}

	if opts.DumpData || !opts.IncludeModel {
		return nil
	}

	limit := max(opts.Parallel, 1)

	var genGroup errgroup.Group
	genGroup.SetLimit(limit)
	for _, mod := range built {
		genGroup.Go(func() error {
			if err := newRenderer(opts).renderDefinition(mod); err != nil {
				return fmt.Errorf("could not generate model %s: %w", mod.Name, err)
			}

			return nil
		})
	}

	return opts.finish(genGroup.Wait())
}

func dumpDefinition(mod *GenDefinition) error {
	var dynamicMod any
	if err := jsonutils.FromDynamicJSON(mod, &dynamicMod); err != nil {
		return err
	}

	return dumpData(os.Stdout, dynamicMod)
}

// modelAnalysis holds the spec data shared by all models of a generation run.
//
// Generation mutates the spec, so an [analysis.Spec] cannot be cached: only the hierarchies
// built by [polymorphismOf] are kept. Analyzing the spec for every model made code generation
// quadratic in the size of the spec (go-swagger/go-swagger#3151).
type modelAnalysis struct {
	// polymorphism holds the roles of the definitions in the polymorphic hierarchies.
	polymorphism *polyAnalysis

	// diagnostics receives the observations of the analysis, see [GenOpts.OnDiagnostic].
	diagnostics *diagnostics
}

func newModelAnalysis(specDoc *loads.Document, opts *GenOpts) *modelAnalysis {
	// the app generators have prepared the hierarchies already; GenerateDefinition and the tests have not
	inheritDiscriminators(specDoc.Spec(), opts)

	return &modelAnalysis{
		polymorphism: polymorphismOf(specDoc.Spec(), opts),
		diagnostics:  opts.diagnostics,
	}
}

func makeGenDefinitionWithAnalysis(name, pkg string, schema spec.Schema, specDoc *loads.Document, opts *GenOpts, sharedAnalysis *modelAnalysis) (*GenDefinition, error) {
	gd, err := makeGenDefinitionHierarchy(name, pkg, "", schema, specDoc, opts, sharedAnalysis)

	if err == nil && gd != nil {
		// before yielding the schema to the renderer, we check if the top-level Validate method gets some content
		// this means that the immediate content of the top level definitions has at least one validation.
		//
		// If none is found at this level and that no special case where no Validate() method is exposed at all
		// (e.g. io.ReadCloser and any types and their aliases), then there is an empty Validate() method which
		// just return nil (the object abides by the runtime.Validatable interface, but knows it has nothing to validate).
		//
		// We do this at the top level because of the possibility of aliased types which always bubble up validation to types which
		// are referring to them. This results in correct but inelegant code with empty validations.
		gd.HasValidations = shallowValidationLookup(gd.GenSchema)
		warnEmptyAdditionalProperties(opts.diagnostics, gd.GenSchema)
		planEnums(opts.LanguageOpts.Mangler, opts.diagnostics, pointerTo("definitions", name), &gd.GenSchema)
		if opts.ValidationConstants {
			planValidationConstants(opts.LanguageOpts.Mangler, &gd.GenSchema)
		}
	}
	return gd, err
}

// warnEmptyAdditionalProperties reports a schema with an empty additionalProperties schema.
func warnEmptyAdditionalProperties(diagnostics *diagnostics, sch GenSchema) {
	if sch.HasAdditionalProperties && sch.AdditionalProperties == nil {
		diagnostics.reportf(SeverityWarning, CodeEmptySchema, "", "the additionalProperties schema of %q is empty: skipped", sch.Name)
	}
}

//nolint:gocyclo,cyclop // maintainers: refactor
func shallowValidationLookup(sch GenSchema) bool {
	// scan top level need for validations
	//
	// NOTE: this supersedes the previous NeedsValidation flag
	// With the introduction of this shallow lookup, it is no more necessary
	// to establish a distinction between HasValidations (e.g. carries on validations)
	// and NeedsValidation (e.g. should have a Validate method with something in it).
	// The latter was almost not used anyhow.

	if sch.IsArray && sch.HasValidations {
		return true
	}
	if sch.IsStream || sch.IsInterface { // these types have no validation - aliased types on those do not implement the Validatable interface
		return false
	}
	if sch.Required || hasFormatValidation(sch.resolvedType) {
		return true
	}
	if sch.HasStringValidations() || sch.HasNumberValidations() || sch.HasEnum() || len(sch.ItemsEnum) > 0 || sch.HasObjectValidations() {
		return true
	}
	for _, a := range sch.AllOf {
		if a.HasValidations {
			return true
		}
	}
	for _, p := range sch.Properties {
		// Using a base type within another structure triggers validation of the base type.
		// The discriminator property in the base type definition itself does not.
		if (p.HasValidations || p.Required) && (!sch.IsBaseType || !sch.IsDiscriminator(p.OriginalName)) || (p.IsAliased || p.IsComplexObject) && !p.IsInterface && !p.IsStream {
			return true
		}
	}
	if sch.IsTuple && (sch.AdditionalItems != nil && (sch.AdditionalItems.HasValidations || sch.AdditionalItems.Required)) {
		return true
	}
	if sch.HasAdditionalProperties && sch.AdditionalProperties != nil && hasUntypedEnum(sch.AdditionalProperties) {
		return true
	}
	if sch.HasAdditionalProperties && sch.AdditionalProperties != nil && (sch.AdditionalProperties.IsInterface || sch.AdditionalProperties.IsStream) {
		return false
	}

	if sch.HasAdditionalProperties && sch.AdditionalProperties != nil && (sch.AdditionalProperties.HasValidations || sch.AdditionalProperties.Required || sch.AdditionalProperties.IsAliased && !sch.AdditionalProperties.IsInterface && !sch.AdditionalProperties.IsStream) {
		return true
	}

	if sch.IsAliased && (sch.IsPrimitive && sch.HasValidations) { // non primitive aliased have either other attributes with validation (above) or shall not validate
		return true
	}
	if sch.HasBaseType || sch.IsSubType {
		return true
	}
	return false
}

// externalRefKind tells how a definition that is only a $ref to an external type is generated.
type externalRefKind uint8

const (
	// notExternalRef is any other schema.
	notExternalRef externalRefKind = iota

	// externalRefAlias is an alias of the external type.
	externalRefAlias

	// externalRefStruct is a struct that embeds the external type, like a $ref to a generated object.
	externalRefStruct
)

// classifyExternalRef tells how a $ref to an external type is generated. The $ref may go through other definitions
// that are only a $ref.
func classifyExternalRef(root *spec.Swagger, schema *spec.Schema) (externalRefKind, error) {
	if schema.Ref.String() == "" {
		return notExternalRef, nil
	}

	seen := make(map[string]struct{})
	for ref := schema.Ref.String(); ref != "" && !isExternal(*schema); ref = schema.Ref.String() {
		if _, isCycle := seen[ref]; isCycle {
			return notExternalRef, nil
		}
		seen[ref] = struct{}{}

		target, err := spec.ResolveRef(root, &schema.Ref)
		if err != nil {
			return notExternalRef, err
		}
		schema = target
	}

	extType, ok := hasExternalType(nil, schema.Extensions) // the type resolver reports a bad x-go-type
	switch {
	case !ok || extType.Embedded:
		return notExternalRef, nil
	case goident.IsBuiltinType(extType.Type):
		return externalRefAlias, nil
	case extType.Hints.Kind == object:
		return externalRefStruct, nil
	case extType.Hints.Kind == "" && (len(schema.Properties) > 0 || len(schema.AllOf) > 0):
		// with no hint, the spec tells that the external type is an object
		return externalRefStruct, nil
	default:
		return externalRefAlias, nil
	}
}

// isClosedExternalRef tells if schema is a direct $ref to an external type whose definition does not allow additional
// properties. A $ref to another $ref embeds a generated struct, which checks its own keys.
func isClosedExternalRef(root *spec.Swagger, schema *spec.Schema) bool {
	target, ok := followRef(root, schema, make(map[string]struct{}))

	return ok && isExternal(*target) && !hasOwnMap(target)
}

// delegatesValidation tells if the code that validates the elements of an array or the values of a map calls their
// Validate method: they are a $ref or an alias. An interface, a stream and an external type with the noValidation hint
// have no such method.
func delegatesValidation(schema *spec.Schema, gen *GenSchema) bool {
	return (schema.Ref.String() != "" || gen.IsAliased) && !gen.IsInterface && !gen.IsStream && !gen.SkipExternalValidation
}

func isExternal(schema spec.Schema) bool {
	extType, ok := hasExternalType(nil, schema.Extensions) // the type resolver reports a bad x-go-type
	return ok && !extType.Embedded
}

func makeGenDefinitionHierarchy(name, pkg, container string, schema spec.Schema, specDoc *loads.Document, opts *GenOpts, sharedAnalysis *modelAnalysis) (*GenDefinition, error) {
	// Check if model is imported from external package using x-go-type
	receiver := "m"
	// models are resolved in the current package
	modelPkg := opts.LanguageOpts.ManglePackageName(path.Base(filepath.ToSlash(pkg)), "definitions")
	resolver := newTypeResolver("", specDoc, opts).withDefinitionPackage(modelPkg)
	resolver.ModelName = name

	if sharedAnalysis == nil {
		sharedAnalysis = newModelAnalysis(specDoc, opts)
	}

	pascalize, ok := opts.funcMap["pascalize"].(func(string) string)
	if !ok {
		return nil, errors.New("internal error: expected pascalize to be func(string) string")
	}

	jsonify, ok := opts.funcMap["json"].(func(any) (string, error))
	if !ok {
		return nil, errors.New("internal error: expected json to be func(any) (string, error)")
	}

	pg := schemaGenContext{
		diagnostics:                opts.diagnostics,
		Path:                       "",
		Name:                       name,
		Receiver:                   receiver,
		IndexVar:                   "i",
		ValueExpr:                  receiver,
		Schema:                     schema,
		Required:                   false,
		TypeResolver:               resolver,
		Named:                      true,
		ExtraSchemas:               make(map[string]GenSchema),
		polymorphism:               sharedAnalysis.polymorphism,
		Container:                  container,
		IncludeValidator:           opts.IncludeValidator,
		IncludeModel:               opts.IncludeModel,
		StrictAdditionalProperties: opts.StrictAdditionalProperties,
		WithXML:                    opts.WithXML,
		StructTags:                 opts.StructTags,
		WantsRootedErrorPath:       opts.WantsRootedErrorPath,
		WantsStringer:              opts.WantsStringer,
		WantsGetters:               opts.WantsGetters,
		WantsDeepCopy:              opts.WantsDeepCopy,
		WantsEnumCI:                opts.AllowEnumCI,
		WantsEnumTypes:             opts.WantsEnumTypes,
		stopOnNameConflict:         opts.StopOnNameConflict,
		mangler:                    opts.LanguageOpts.Mangler,
		pascalize:                  pascalize,
		jsonify:                    jsonify,
	}

	if err := pg.makeGenSchema(); err != nil {
		return nil, fmt.Errorf("could not generate schema for %s: %w", name, err)
	}

	member := pg.polymorphismMember(name)
	if member != nil && member.Role.IsPolymorphic() {
		if err := makeRootHierarchy(&pg, schema, pkg, member, specDoc, opts, sharedAnalysis); err != nil {
			return nil, err
		}
	}

	if member != nil && member.Parent != "" {
		if err := makeSubTypeHierarchy(&pg, schema, name, pkg, member, specDoc, opts, sharedAnalysis); err != nil {
			return nil, err
		}
	}

	if member != nil && member.Role.IsPolymorphic() {
		// the unexported struct is named after the Go name, as the template does: x-go-name may change it
		pg.GenSchema.PolyCases = polyCases(member, pg.mangler.CamelName(pg.GenSchema.Name))
		pg.GenSchema.PolyStructs = polyStructs(member, pg.mangler.CamelName(pg.GenSchema.Name), pg.mangler.CamelName)
		pg.GenSchema.ChainProperties = chainPropertiesOf(&pg.GenSchema)
	}

	if opts.StrictAdditionalProperties {
		rejectUndeclaredKeys(&pg.GenSchema, specDoc.Spec(), &schema, opts.WantsObjectAsMap)
	}

	defaultImports := modelDefaultImports()
	imports := findImports(&pg.GenSchema)
	for _, extra := range pg.ExtraSchemas {
		// extra schemas are rendered in the same file: an anonymous allOf member may embed an external type
		maps.Copy(imports, findImports(&extra))
	}
	if err := pkgnames.EnsureDedupedImports(defaultImports, imports); err != nil {
		return nil, err
	}

	var targetImport string
	if !opts.skipImports { // for some targets, e.g. markdown, we skip imports
		var err error
		targetImport, err = opts.targetImport()
		if err != nil {
			return nil, errTarget(opts.Target, err)
		}
	}

	return &GenDefinition{
		GenCommon: GenCommon{
			Copyright:        opts.Copyright,
			TargetImportPath: targetImport,
		},
		Package:        modelPkg,
		CliPackage:     opts.CliPackage,
		GenSchema:      pg.GenSchema,
		DependsOn:      pg.Dependencies,
		DefaultImports: defaultImports,
		ExtraSchemas:   gatherExtraSchemas(opts, pg.ExtraSchemas),
		Imports:        imports,
		External:       isExternal(schema),
	}, nil
}

// makeRootHierarchy completes the GenSchema of a definition that declares a discriminator, so that it renders as an
// interface.
func makeRootHierarchy(pg *schemaGenContext, schema spec.Schema, pkg string, pm *polyMember, specDoc *loads.Document, opts *GenOpts, sharedAnalysis *modelAnalysis) error {
	// when these 2 are true then the schema will render as an interface
	pg.GenSchema.IsBaseType = true
	pg.GenSchema.IsExported = true
	pg.GenSchema.DiscriminatorField = pm.DiscriminatorField

	if pg.GenSchema.Discriminates == nil {
		pg.GenSchema.Discriminates = make(map[string]string)
	}
	pg.GenSchema.Discriminates[pm.DiscriminatorValue] = pm.GoType
	pg.GenSchema.DiscriminatorValue = pm.DiscriminatorValue
	setDiscriminators(&pg.GenSchema, pm, &schema, specDoc.Spec())

	for _, childName := range pm.Children {
		child := pm.Hierarchy.Members[childName]
		pg.GenSchema.Discriminates[child.DiscriminatorValue] = child.GoType
	}

	addAsMethod(pg.GenSchema.Properties)

	// the impl struct holds the properties of its allOf members as private fields too, except those of the
	// members embedded in its interface
	built := builtAllOfMembers(&schema, opts.WantsObjectAsMap)
	for i := range pg.GenSchema.AllOf {
		member := &pg.GenSchema.AllOf[i]
		if embedsInInterface(member) {
			continue
		}
		member.IsFlatMember = true
		if !member.IsAnonymous && i < len(built) && schema.AllOf[built[i]].Ref.String() != "" {
			// a named member, e.g. hoisted by a full flatten, is a $ref without properties: take those of its
			// definition
			ref := schema.AllOf[built[i]].Ref
			target, err := spec.ResolveRef(specDoc.Spec(), &ref)
			if err != nil {
				return err
			}
			memberName, _ := localDefinitionName(ref)
			def, err := makeGenDefinitionHierarchy(memberName, pkg, pg.GenSchema.Name, *target, specDoc, opts, sharedAnalysis)
			if err != nil {
				return err
			}
			member.Properties = def.Properties
		}
		addAsMethod(member.Properties)
		for j := range member.Properties {
			if member.Properties[j].Name == pg.GenSchema.DiscriminatorField {
				// the member has no discriminator key: force its discriminator property non-nullable, as
				// buildProperties does for the root's own
				member.Properties[j].IsNullable = false
			}
		}
	}

	if pg.GenSchema.UndeclaredKeys == nil {
		// the map of an inline member keeps the keys that no property declares, as it does for a subtype
		pg.GenSchema.UndeclaredKeys = undeclaredKeysOf(&pg.GenSchema, specDoc.Spec(), &schema, built)
	}

	return nil
}

// setDiscriminators sets the discriminators of gs, the type of member, and those that schema, its definition, does not
// declare as a property.
func setDiscriminators(gs *GenSchema, member *polyMember, schema *spec.Schema, root *spec.Swagger) {
	fields := []string{gs.DiscriminatorField}
	if member != nil && len(member.DiscriminatorFields) > 0 {
		fields = member.DiscriminatorFields
	}
	gs.DiscriminatorFields = fields
	gs.UndeclaredDiscriminators = nil
	for _, field := range fields {
		if !declaresProperty(root, schema, field, make(map[string]struct{})) {
			gs.UndeclaredDiscriminators = append(gs.UndeclaredDiscriminators, field)
		}
	}
	gs.DiscriminatorUndeclared = len(gs.UndeclaredDiscriminators) > 0
}

// makeSubTypeHierarchy completes the GenSchema of a subtype: it replaces each allOf $ref to a parent with the
// GenSchema of that parent, then removes the properties declared more than once.
func makeSubTypeHierarchy(pg *schemaGenContext, schema spec.Schema, name, pkg string, member *polyMember, specDoc *loads.Document, opts *GenOpts, sharedAnalysis *modelAnalysis) error {
	if !pg.GenSchema.IsBaseType {
		// an intermediate type keeps the discriminator its factory switches on
		pg.GenSchema.DiscriminatorField = member.DiscriminatorField
	}
	pg.GenSchema.DiscriminatorValue = member.DiscriminatorValue
	setDiscriminators(&pg.GenSchema, member, &schema, specDoc.Spec())
	pg.GenSchema.IsSubType = true
	knownProperties := make(map[string]struct{})

	for position, i := range builtAllOfMembers(&schema, opts.WantsObjectAsMap) {
		ss := schema.AllOf[i]
		if pg.GenSchema.AllOf == nil {
			opts.diagnostics.reportf(SeverityWarning, CodeEmptySchema, pointerTo("definitions", name, "allOf", strconv.Itoa(i)),
				"the resolved schema of allOf[%d] in %q is empty: skipped", i, name)
			continue
		}
		gs, err := parentDefinition(ss.Ref, pkg, pg.GenSchema.Name, specDoc, opts, sharedAnalysis)
		if err != nil {
			return err
		}
		if gs == nil {
			continue
		}
		pg.GenSchema.AllOf[position] = gs.GenSchema
		schPtr := &pg.GenSchema.AllOf[position]
		if schPtr.AdditionalItems != nil {
			schPtr.AdditionalItems.IsBaseType = true
		}
		if schPtr.AdditionalProperties != nil {
			schPtr.AdditionalProperties.IsBaseType = true
		}
		for j := range schPtr.Properties {
			schPtr.Properties[j].IsBaseType = true
			knownProperties[schPtr.Properties[j].Name] = struct{}{}
		}
		markInheritedMember(schPtr, pg.GenSchema.Owner, pg.polymorphismMember(name), ss.Ref)
	}

	dedupeAllOfProperties(pg.GenSchema.AllOf, knownProperties)
	pg.GenSchema.UndeclaredKeys = undeclaredKeysOf(&pg.GenSchema, specDoc.Spec(), &schema, builtAllOfMembers(&schema, opts.WantsObjectAsMap))

	return nil
}

// undeclaredKeysOf returns the map of the subtype gs that keeps the JSON keys that no type of its hierarchy declares,
// or nil when no type of the hierarchy allows additionalProperties, or when a named allOf member keeps them. schema is
// the definition of gs, and built the positions in schema.AllOf of the members of gs.
//
// The map of the subtype owns the keys, else the map of its first inline allOf member, else the map of its base
// type. A member is a candidate when the struct of the subtype holds its map as an exported field.
//
// A named member that keeps keys (see [GenSchema.CapturesKeys]) decodes itself: it is an inline member hoisted to a
// type. It owns the keys, unless the subtype has a map: it then receives only the keys it declares.
func undeclaredKeysOf(gs *GenSchema, root *spec.Swagger, schema *spec.Schema, built []int) *GenUndeclaredKeys {
	hasMap := func(s *GenSchema) bool {
		return s.HasAdditionalProperties && s.AdditionalProperties != nil
	}

	for position := range gs.AllOf {
		member := &gs.AllOf[position]
		if member.IsAnonymous || member.IsBaseType || !member.CapturesKeys || member.OwnKeysOnly {
			continue
		}
		if !hasMap(gs) {
			return nil
		}
		if position >= len(built) {
			continue
		}
		own := make(map[string]struct{})
		collectDeclaredKeys(root, &schema.AllOf[built[position]], own, make(map[string]struct{}))
		member.OwnKeysOnly = true
		member.SiblingKeys = nil
		member.OwnKeys = slices.Sorted(maps.Keys(own))
	}

	var owner *GenSchema
	switch {
	case hasMap(gs):
		owner = gs
	default:
		for _, base := range []bool{false, true} {
			for i := range gs.AllOf {
				member := &gs.AllOf[i]
				if member.IsBaseType != base || !hasMap(member) || !member.IsExported || member.IsSubType {
					continue
				}
				if !base && !member.IsAnonymous {
					continue // a named member decodes itself
				}
				owner = member

				break
			}
			if owner != nil {
				break
			}
		}
	}
	if owner == nil {
		return nil
	}

	declared := make(map[string]struct{})
	collectDeclaredKeys(root, schema, declared, make(map[string]struct{}))

	return &GenUndeclaredKeys{
		Field:    owner.MapField,
		Value:    owner.AdditionalProperties,
		Declared: slices.Sorted(maps.Keys(declared)),
	}
}

// rejectUndeclaredKeys sets the decoder of gs to reject the JSON keys that no type of its composition declares, under
// --strict-additional-properties. gs is a definition decoded by serializers/sub-type.gotmpl (a subtype, or a type
// with polymorphic properties) or by the unexported struct of a base or an intermediate type. schema is its
// definition.
//
// As for a plain allOf (see [schemaGenContext.markStrictMembers]), gs rejects nothing when a map keeps the keys, or
// when a member is an external type, whose JSON names are not known.
func rejectUndeclaredKeys(gs *GenSchema, root *spec.Swagger, schema *spec.Schema, objectAsMap bool) {
	if gs.UndeclaredKeys != nil || (!gs.IsSubType && !gs.HasBaseType && !gs.IsBaseType) {
		return
	}
	if gs.HasAdditionalProperties && gs.AdditionalProperties != nil {
		return
	}
	for i := range gs.AllOf {
		if gs.AllOf[i].CapturesKeys {
			return
		}
	}
	for i := range schema.AllOf {
		if classifyAllOfMember(&schema.AllOf[i], objectAsMap) == allOfMemberExternal {
			return
		}
	}

	declared := make(map[string]struct{})
	collectDeclaredKeys(root, schema, declared, make(map[string]struct{}))
	gs.UndeclaredKeys = &GenUndeclaredKeys{Declared: slices.Sorted(maps.Keys(declared)), Reject: true}
}

// memberMap tells if field is the map of an inline allOf member of gs.
func memberMap(gs *GenDefinition, field string) bool {
	for i := range gs.AllOf {
		if member := &gs.AllOf[i]; member.IsAnonymous && member.MapField == field {
			return true
		}
	}

	return false
}

// parentDefinition follows the $ref of an allOf member of a subtype. It returns the GenDefinition of the target when
// the target declares a discriminator, and nil otherwise.
func parentDefinition(memberRef spec.Ref, pkg, container string, specDoc *loads.Document, opts *GenOpts, sharedAnalysis *modelAnalysis) (*GenDefinition, error) {
	ref := memberRef
	for ref.String() != "" {
		rsch, err := spec.ResolveRef(specDoc.Spec(), &ref)
		if err != nil {
			return nil, err
		}
		if rsch != nil && rsch.Ref.String() != "" {
			ref = rsch.Ref
			continue
		}
		if rsch == nil || rsch.Discriminator == "" {
			return nil, nil //nolint:nilnil // a member without a discriminator is a composition, not a parent
		}

		parent := strings.TrimPrefix(memberRef.String(), "#/definitions/")
		gs, err := makeGenDefinitionHierarchy(parent, pkg, container, *rsch, specDoc, opts, sharedAnalysis)
		if err != nil {
			return nil, err
		}
		gs.IsBaseType = true
		gs.IsExported = true
		gs.IsSubType = false // an intermediate type is a base type to its subtypes, with or without properties
		// the interface of an intermediate subtype embeds its parent by the Go name, which x-go-name may set
		if i := strings.LastIndexByte(gs.GoType, '.'); i >= 0 {
			gs.GoType = gs.GoType[:i+1] + gs.GoName
		} else {
			gs.GoType = gs.GoName
		}
		if len(gs.ChainProperties) > 0 {
			// the parent passes on the properties of its whole chain: a leaf of an intermediate type sees
			// its parent as flat as a root, with the map of its base type
			keys := gs.UndeclaredKeysMap()
			fromMember := keys != nil && memberMap(gs, keys.Field)
			gs.Properties = slices.Clone(gs.ChainProperties)
			gs.AllOf = nil
			if keys != nil && !gs.HasAdditionalProperties {
				field := keys.Field
				if fromMember {
					// the map of an inline allOf member of the parent is named after the member
					// (AO1AdditionalProperties), as a map of a member of the subtype may be: name it after the parent
					field = opts.LanguageOpts.Mangler.GoName(parent + " additionalProperties")
				}
				gs.HasAdditionalProperties = true
				gs.AdditionalProperties = keys.Value
				gs.MapField = field
				if field != keys.Field {
					// the values validate through the renamed map
					gs.AdditionalProperties = rebasedValue(keys.Value, gs.ValueExpression+"."+keys.Field, gs.ValueExpression+"."+field)
				}
				gs.ValueExpression += "." + field // as buildAdditionalProperties does for the root
			}
		}

		return gs, nil
	}

	return nil, nil //nolint:nilnil // an inline member is not a parent
}

// rebasedValue returns a copy of value, the values of a map, with the value expressions of the value, its items and
// its nested map values moved from the map expression from to to.
func rebasedValue(value *GenSchema, from, to string) *GenSchema {
	if value == nil {
		return nil
	}
	rebased := *value
	if rest, ok := strings.CutPrefix(rebased.ValueExpression, from); ok {
		rebased.ValueExpression = to + rest
	}
	rebased.Items = rebasedValue(value.Items, from, to)
	rebased.AdditionalProperties = rebasedValue(value.AdditionalProperties, from, to)

	return &rebased
}

// dedupeAllOfProperties keeps the first occurrence of each property across the allOf members. A property known from
// a parent is dropped from the other members.
func dedupeAllOfProperties(allOf GenSchemaList, knownProperties map[string]struct{}) {
	alreadySeen := make(map[string]struct{})
	for i, ss := range allOf {
		var remainingProperties GenSchemaList
		for _, p := range ss.Properties {
			if _, ok := knownProperties[p.Name]; ok && !ss.IsBaseType {
				continue
			}
			if _, seen := alreadySeen[p.Name]; seen {
				continue
			}
			remainingProperties = append(remainingProperties, p)
			alreadySeen[p.Name] = struct{}{}
		}
		allOf[i].Properties = remainingProperties
	}
}

// addAsMethod makes the value expression of each property call the accessor method of a polymorphic type.
func addAsMethod(properties GenSchemaList) {
	for j := range properties {
		field := properties[j].ValueExpression
		if strings.HasSuffix(field, asMethod) {
			continue
		}

		properties[j] = *readWithAccessor(&properties[j], field)
		properties[j].ValueExpression = field + asMethod
	}
}

// readWithAccessor returns a copy of schema that reads the values below field, such as m.Host.Name or m.Tags[i], from
// the result of its accessor method: m.Host().Name. The copy shares no nested schema with the original, which another
// type may render with plain fields.
func readWithAccessor(schema *GenSchema, field string) *GenSchema {
	if schema == nil {
		return nil
	}

	clone := *schema
	if below, ok := strings.CutPrefix(clone.ValueExpression, field); ok && !strings.HasPrefix(below, asMethod) {
		clone.ValueExpression = field + asMethod + below
	}
	clone.Items = readWithAccessor(schema.Items, field)
	clone.AdditionalItems = readWithAccessor(schema.AdditionalItems, field)
	clone.AdditionalProperties = readWithAccessor(schema.AdditionalProperties, field)
	clone.Properties = slices.Clone(schema.Properties)
	for i := range clone.Properties {
		clone.Properties[i] = *readWithAccessor(&clone.Properties[i], field)
	}
	clone.AllOf = slices.Clone(schema.AllOf)
	for i := range clone.AllOf {
		clone.AllOf[i] = *readWithAccessor(&clone.AllOf[i], field)
	}

	return &clone
}

func findImports(sch *GenSchema) map[string]string {
	imp := make(map[string]string, sensibleDefaultMapAlloc)
	t := sch.resolvedType
	importFormat(imp, t.goFormat)
	if t.Pkg != "" && t.PkgAlias != "" {
		imp[t.PkgAlias] = t.Pkg
	}
	if t.IsEmbedded && t.ElemType != nil {
		if t.ElemType.Pkg != "" && t.ElemType.PkgAlias != "" {
			imp[t.ElemType.PkgAlias] = t.ElemType.Pkg
		}
	}
	if sch.Items != nil {
		sub := findImports(sch.Items)
		maps.Copy(imp, sub)
	}
	if sch.AdditionalItems != nil {
		sub := findImports(sch.AdditionalItems)
		maps.Copy(imp, sub)
	}
	if sch.Object != nil {
		sub := findImports(sch.Object)
		maps.Copy(imp, sub)
	}
	if sch.Properties != nil {
		for _, props := range sch.Properties {
			p := props
			sub := findImports(&p)
			maps.Copy(imp, sub)
		}
	}
	if sch.AdditionalProperties != nil {
		sub := findImports(sch.AdditionalProperties)
		maps.Copy(imp, sub)
	}
	if sch.AllOf != nil {
		for _, props := range sch.AllOf {
			p := props
			sub := findImports(&p)
			maps.Copy(imp, sub)
		}
	}
	for k, v := range sch.ExtraImports {
		if k != "" && v != "" {
			imp[k] = v
		}
	}

	return imp
}

type schemaGenContext struct {
	Required                   bool
	AdditionalProperty         bool
	Untyped                    bool
	Named                      bool
	IsVirtual                  bool
	IsTuple                    bool
	IncludeValidator           bool
	IncludeModel               bool
	StrictAdditionalProperties bool
	WantsRootedErrorPath       bool
	WantsStringer              bool
	WantsGetters               bool
	WantsDeepCopy              bool
	WithXML                    bool
	WantsEnumCI                bool
	WantsEnumTypes             bool   // give inline enums a defined type: see [schemaGenContext.enumTypeName]
	typeName                   string // Go name of the type the properties go into, when Name does not give it
	enumItemsPrefix            string // prefix of the constants of the enum of items, set by the property
	Index                      int

	Path         string
	Name         string
	ParamName    string
	Accessor     string
	Receiver     string
	IndexVar     string
	KeyVar       string
	ValueExpr    string
	Container    string
	Schema       spec.Schema
	TypeResolver *typeResolver
	StructTags   []string

	GenSchema      GenSchema
	Dependencies   []string // NOTE: Dependencies is actually set nowhere
	ExtraSchemas   map[string]GenSchema
	polymorphism  *polyAnalysis // roles of the definitions, shared by the run
	owner         GenOwner      // owner of the schemas built from this context
	isComposition bool          // the context builds an allOf member: its properties go to the owner

	// force to use container in inlined definitions (for deconflicting)
	UseContainerInName bool
	// indicates is the schema is part of a slice or a map
	IsElem bool
	// indicates is the schema is part of a struct
	IsProperty bool

	mangler   naming.Mangler
	pascalize func(string) string
	jsonify   func(any) (string, error)

	// diagnostics receives the observations of the model builder, see [GenOpts.OnDiagnostic]. Branches share it.
	diagnostics *diagnostics

	// Name conflicts between properties and generated methods, see reserved_names.go.
	stopOnNameConflict bool              // see [GenOpts.StopOnNameConflict]
	goName             string            // Go name of a property, when its parent renamed it
	tupleLen           int               // number of elements of an inline tuple, whose properties are P0, P1...
	specName           string            // name of a property in the spec, when Name is another one: see [schemaGenContext.NewStructBranch]
	propertyGoNames    map[string]string // Go names of the properties, by spec name, set by buildProperties
	propertyNumbered   map[string]bool   // properties whose Go name got a number, by spec name, set by buildProperties
	structNames        *structNames      // names of the fields of the type, which its inline allOf members share
}

func (sg *schemaGenContext) NewSliceBranch(schema *spec.Schema) *schemaGenContext {
	pg := sg.shallowClone()
	indexVar := pg.IndexVar
	if pg.Path == "" {
		pg.Path = "strconv.Itoa(" + indexVar + ")"
	} else {
		pg.Path = pg.Path + "+ \".\" + strconv.Itoa(" + indexVar + ")"
	}
	hasElemType := sg.GenSchema.ElemType != nil // not known for an external type with the kind hint "array"

	// check who is parent, if it's a base type then rewrite the value expression
	if sg.polymorphism != nil {
		rewriteValueExpr := sg.polymorphism.Role(sg.TypeResolver.ModelName).IsPolymorphic()
		// the private field holds the array only when the array is a property of its owner: an array in a map or in
		// another array is reached through its container
		isOwnProperty := sg.IsProperty && !sg.IsElem
		// nor is it a private field below another property: in an inline allOf, or in a map
		isNested := sg.ValueExpr != sg.Receiver && sg.ValueExpr != sg.Receiver+"."+sg.goName
		if !isNested && ((pg.IndexVar == "i" && rewriteValueExpr) || (hasElemType && sg.GenSchema.ElemType.IsBaseType && isOwnProperty)) {
			if !sg.GenSchema.IsAliased {
				pg.ValueExpr = sg.Receiver + "." + sg.mangler.CamelName(sg.GenSchema.Name) + "Field"
			} else {
				pg.ValueExpr = sg.Receiver
			}
		}
	}
	sg.GenSchema.IsBaseType = hasElemType && sg.GenSchema.ElemType.HasDiscriminator
	pg.IndexVar = indexVar + "i"
	pg.ValueExpr = pg.ValueExpr + "[" + indexVar + "]"
	pg.Schema = *schema
	pg.Required = false
	pg.IsElem = true
	if sg.IsVirtual {
		pg.TypeResolver = sg.TypeResolver.NewWithModelName(sg.TypeResolver.ModelName)
	}

	// when this is an anonymous complex object, this needs to become a ref
	return pg
}

func (sg *schemaGenContext) NewAdditionalItems(schema *spec.Schema) *schemaGenContext {
	pg := sg.shallowClone()
	indexVar := pg.IndexVar
	pg.Name = sg.Name + " items"
	itemsLen := sg.tupleLen
	if sg.Schema.Items != nil {
		itemsLen = sg.Schema.Items.Len()
	}
	var mod string
	if itemsLen > 0 {
		mod = "+" + strconv.Itoa(itemsLen)
	}
	if pg.Path == "" {
		pg.Path = "strconv.Itoa(" + indexVar + mod + ")"
	} else {
		pg.Path = pg.Path + "+ \".\" + strconv.Itoa(" + indexVar + mod + ")"
	}
	pg.IndexVar = indexVar
	pg.ValueExpr = sg.ValueExpr + "." + sg.GenSchema.GoName + "Items[" + indexVar + "]"
	pg.Schema = spec.Schema{}
	if schema != nil {
		pg.Schema = *schema
	}
	pg.Required = false
	return pg
}

func (sg *schemaGenContext) NewTupleElement(schema *spec.Schema, index int) *schemaGenContext {
	pg := sg.shallowClone()
	if pg.Path == "" {
		pg.Path = "\"" + strconv.Itoa(index) + "\""
	} else {
		pg.Path = pg.Path + "+ \".\"+\"" + strconv.Itoa(index) + "\""
	}
	pg.ValueExpr = pg.ValueExpr + ".P" + strconv.Itoa(index)

	pg.Required = true
	pg.IsTuple = true
	pg.Schema = *schema

	return pg
}

// NewStructBranch returns the context that builds the property name.
//
// A property whose Go name got a number, such as MyProp2, is built under this name: the names derived from it (private
// field, hoisted types, enum constants) are distinct from those of the property MyProp.
func (sg *schemaGenContext) NewStructBranch(name string, schema spec.Schema) *schemaGenContext {
	pg := sg.shallowClone()
	segment := name
	if sg.tupleLen > 0 {
		segment = strings.TrimPrefix(name, tupleElementPrefix) // the errors have the index of the element
	}
	if sg.Path == "" {
		pg.Path = fmt.Sprintf("%q", segment)
	} else {
		pg.Path = pg.Path + "+\".\"+" + fmt.Sprintf("%q", segment)
	}
	pg.Name = name
	pg.typeName, pg.enumItemsPrefix = "", ""
	pg.goName = goident.SchemaName(&schema, name, sg.mangler)
	if renamed, ok := sg.propertyGoNames[name]; ok {
		pg.goName = renamed
	}
	if sg.propertyNumbered[name] {
		pg.Name, pg.specName = pg.goName, name
	}
	pg.ValueExpr = pg.ValueExpr + "." + pg.goName
	pg.Schema = schema
	pg.IsProperty = true
	// not the status of the parent: the context of an allOf member has the one of the property that holds the allOf
	pg.Required = slices.Contains(sg.Schema.Required, name)
	return pg
}

func (sg *schemaGenContext) NewCompositionBranch(schema spec.Schema, index int) *schemaGenContext {
	pg := sg.shallowClone()
	pg.Schema = schema
	pg.Name = "AO" + strconv.Itoa(index)
	if sg.Name != sg.TypeResolver.ModelName {
		pg.Name = sg.Name + pg.Name
	}
	pg.typeName = sg.ownerTypeName() // the properties of a member go into the composed type
	pg.Index = index
	pg.isComposition = true
	return pg
}

func (sg *schemaGenContext) NewAdditionalProperty(schema spec.Schema) *schemaGenContext {
	pg := sg.shallowClone()
	pg.Schema = schema
	if pg.KeyVar == "" {
		pg.ValueExpr = sg.ValueExpr
	}
	pg.KeyVar += "k"
	pg.ValueExpr += "[" + pg.KeyVar + "]"
	pg.Path = pg.KeyVar
	pg.GenSchema.Suffix = "Value"
	if sg.Path != "" {
		pg.Path = sg.Path + "+\".\"+" + pg.KeyVar
	}
	pg.IsElem = true
	// propagates the special IsNullable override for maps of slices and
	// maps of aliased types.
	pg.GenSchema.IsMapNullOverride = sg.GenSchema.IsMapNullOverride
	return pg
}

func (sg *schemaGenContext) MergeResult(other *schemaGenContext, liftsRequired bool) {
	sg.GenSchema.HasValidations = sg.GenSchema.HasValidations || mergeValidation(other)
	sg.GenSchema.HasContextValidations = sg.GenSchema.HasContextValidations || other.GenSchema.HasContextValidations

	if liftsRequired && other.GenSchema.AdditionalProperties != nil && other.GenSchema.AdditionalProperties.Required &&
		!other.isFlatMemberOfPolymorphic() { // the map of a flat member is a field of the impl struct, never required
		sg.GenSchema.Required = true
	}
	if liftsRequired && other.GenSchema.Required {
		sg.GenSchema.Required = other.GenSchema.Required
	}

	if other.GenSchema.HasBaseType {
		sg.GenSchema.HasBaseType = other.GenSchema.HasBaseType
	}

	sg.Dependencies = append(sg.Dependencies, other.Dependencies...)

	// lift extra schemas
	maps.Copy(sg.ExtraSchemas, other.ExtraSchemas)
	if other.GenSchema.IsMapNullOverride {
		sg.GenSchema.IsMapNullOverride = true
	}

	// lift extra imports
	if other.GenSchema.Pkg != "" && other.GenSchema.PkgAlias != "" {
		sg.GenSchema.ExtraImports[other.GenSchema.PkgAlias] = other.GenSchema.Pkg
	}
	maps.Copy(sg.GenSchema.ExtraImports, other.GenSchema.ExtraImports)
}

func (sg *schemaGenContext) GoName() string {
	return goName(&sg.Schema, sg.Name)
}

func (sg *schemaGenContext) shallowClone() *schemaGenContext {
	pg := new(schemaGenContext)
	*pg = *sg
	if pg.Container == "" {
		pg.Container = sg.Name
	}
	pg.GenSchema = GenSchema{StructTags: sg.StructTags}
	pg.goName = ""
	pg.tupleLen = 0
	pg.specName = ""
	pg.propertyGoNames = nil
	pg.propertyNumbered = nil
	pg.structNames = nil
	pg.Dependencies = nil
	pg.Named = false
	pg.isComposition = false
	pg.Index = 0
	pg.IsTuple = false
	pg.IncludeValidator = sg.IncludeValidator
	pg.IncludeModel = sg.IncludeModel
	pg.StrictAdditionalProperties = sg.StrictAdditionalProperties
	return pg
}

func (sg *schemaGenContext) schemaValidations() sharedValidations {
	model := sg.Schema

	isRequired := sg.Required
	if model.Default != nil || model.ReadOnly {
		// when readOnly or default is specified, this disables Required validation (Swagger-specific)
		isRequired = false
		if sg.Required {
			sg.diagnostics.reportf(SeverityWarning, CodeRequiredDefault, "",
				"property %q is required, with a default value or readOnly: the required validation is skipped", sg.Name)
		}
	}

	v := model.Validations()
	if model.Format == binary {
		// the type resolver clears these later on, with a warning: see [guardFormatConflicts]
		v.ClearStringValidations()
		v.Enum = nil
	}
	return sharedValidations{
		Required:            sg.Required, /* maintainers: guard for cases with discriminator field, default and readOnly*/
		SchemaValidations:   v,
		HasSliceValidations: v.HasArrayValidations() || v.HasEnum(),
		HasValidations:      hasValidations(&model, isRequired),
	}
}

//nolint:gocognit,gocyclo,cyclop,maintidx // maintainers: refactor
func (sg *schemaGenContext) buildProperties() error {
	if sg.tupleLen > 0 {
		sg.GenSchema.Properties = make(GenSchemaList, sg.tupleLen)
	}

	if err := sg.resolvePropertyNames(); err != nil {
		return err
	}

	// in a stable order: the types hoisted from the properties get unique names in this order
	for _, k := range slices.Sorted(maps.Keys(sg.Schema.Properties)) {
		vv := sg.Schema.Properties[k]
		v := vv

		// check if this requires de-anonymizing, if so lift this as a new struct and extra schema
		tpe, err := sg.TypeResolver.ResolveSchema(&vv, true, sg.IsTuple || slices.Contains(sg.Schema.Required, k))
		if err != nil {
			return err
		}
		if sg.Schema.Discriminator == k {
			tpe.IsNullable = false
		}

		var hasValidation bool
		typeSuffix := k // names the types hoisted from the property
		if sg.propertyNumbered[k] {
			typeSuffix = sg.propertyGoNames[k]
		}
		inferred := sg.ownerTypeName() + sg.mangler.ExportedName(typeSuffix) // the prefix of the constants of an inline enum
		enumType, isEnumType, err := sg.enumTypeName(&vv, &tpe, sg.Name+"."+k, inferred)
		if err != nil {
			return err
		}

		switch {
		case isEnumType:
			// an inline enum with a defined type: hoist it as a new type, and refer to it
			field, err := sg.makeNewEnumType(enumType, inferred, v)
			if err != nil {
				return err
			}
			vv = *field
			hasValidation = true
		case tpe.IsComplexObject && tpe.IsAnonymous &&
			(len(v.Properties) > 0 || embedsRefMember(&v, sg.TypeResolver.objectAsMap) || sg.composesPolymorphicProperty(&v)):
			// this is an anonymous complex construct: build a new type for it. An inline allOf that embeds a $ref
			// member, or has a polymorphic property, needs JSON methods, which an anonymous struct cannot declare.
			pg := sg.makeNewStruct(sg.makeRefName()+sg.mangler.GoName(typeSuffix), v)
			// pg.Path stays empty: the validator of sg adds the path of the property to the errors of the new type
			pg.IsTuple = sg.IsTuple
			if err := pg.makeGenSchema(); err != nil {
				return err
			}
			if v.Discriminator != "" {
				pg.GenSchema.IsBaseType = true
				pg.GenSchema.IsExported = true
				pg.GenSchema.HasBaseType = true
			}

			vv = *spec.RefProperty("#/definitions/" + pg.Name)
			hasValidation = pg.GenSchema.HasValidations
			sg.ExtraSchemas[pg.Name] = pg.GenSchema
			// NOTE: MergeResult lifts validation status and extra schemas
			sg.MergeResult(pg, false)
		}

		emprop := sg.NewStructBranch(k, vv)
		emprop.IsTuple = sg.IsTuple
		emprop.enumItemsPrefix = sg.ownerTypeName() + emprop.goName + "Items"

		if err := emprop.makeGenSchema(); err != nil {
			return err
		}

		// whatever the validations says, if we have an any, do not validate, except its enum: the values may be
		// compared without a type.
		switch {
		case hasUntypedEnum(&emprop.GenSchema):
			emprop.GenSchema.HasValidations = true
			sg.GenSchema.HasValidations = true
		case emprop.GenSchema.IsStream || emprop.GenSchema.IsInterface:
			emprop.GenSchema.HasValidations = false
		case hasValidation || emprop.GenSchema.HasValidations || emprop.GenSchema.Required || emprop.GenSchema.IsAliased || len(emprop.GenSchema.AllOf) > 0:
			emprop.GenSchema.HasValidations = true
			sg.GenSchema.HasValidations = true
		}

		// generates format validation on property
		emprop.GenSchema.HasValidations = emprop.GenSchema.HasValidations || hasFormatValidation(tpe)

		if emprop.Schema.Ref.String() != "" {
			// expand the schema of this property, so we take informed decisions about its type
			ref := emprop.Schema.Ref
			var sch *spec.Schema
			for ref.String() != "" {
				var rsch *spec.Schema
				var err error
				specDoc := sg.TypeResolver.Doc
				rsch, err = spec.ResolveRef(specDoc.Spec(), &ref)
				if err != nil {
					return err
				}
				if rsch == nil {
					return errors.New("spec.ResolveRef returned nil schema")
				}
				if rsch.Ref.String() != "" {
					ref = rsch.Ref
					continue
				}
				ref = spec.Ref{}
				sch = rsch
			}

			if m := emprop.polymorphismMemberOfRef(emprop.Schema.Ref); m != nil {
				if m.Role.IsPolymorphic() {
					// a root or an intermediate type: the property holds a polymorphic value
					emprop.GenSchema.IsBaseType = true
					emprop.GenSchema.IsNullable = false
					emprop.GenSchema.HasBaseType = true
				} else if m.Parent != "" {
					emprop.GenSchema.IsSubType = true
				}
			}

			// set property name
			nm := filepath.Base(emprop.Schema.Ref.GetURL().Fragment)

			tr := sg.TypeResolver.NewWithModelName(goName(&emprop.Schema, sg.mangler.GoName(nm)))
			ttpe, err := tr.ResolveSchema(sch, false, true)
			if err != nil {
				return err
			}
			if ttpe.IsAliased && !emprop.GenSchema.checksFormat() {
				emprop.GenSchema.IsAliased = true
			}

			// lift validations
			hv := hasValidations(sch, false)

			// include format validation, excluding binary
			hv = hv || hasFormatValidation(ttpe)

			// a base type property is always validated against the base type
			// exception: for the base type definition itself (see shallowValidationLookup())
			if (hv || emprop.GenSchema.IsBaseType) && !emprop.GenSchema.IsInterface && !emprop.GenSchema.IsStream {
				emprop.GenSchema.HasValidations = true
			}
			if ttpe.HasAdditionalItems && sch.AdditionalItems.Schema != nil {
				// when AdditionalItems specifies a Schema, there is a validation
				// check if we stepped upon an exception
				child, err := tr.ResolveSchema(sch.AdditionalItems.Schema, false, true)
				if err != nil {
					return err
				}
				if !child.IsInterface && !child.IsStream {
					emprop.GenSchema.HasValidations = true
				}
			}
			if ttpe.IsMap && sch.AdditionalProperties != nil && sch.AdditionalProperties.Schema != nil {
				// when AdditionalProperties specifies a Schema, there is a validation
				// check if we stepped upon an exception
				child, err := tr.ResolveSchema(sch.AdditionalProperties.Schema, false, true)
				if err != nil {
					return err
				}
				if !child.IsInterface && !child.IsStream {
					emprop.GenSchema.HasValidations = true
				}
			}
		}

		if sg.Schema.Discriminator == k {
			// this is the discriminator property:
			// it is required, but forced as non-nullable,
			// since we never fill it with a zero-value
			//
			// maintainers: when no other property than discriminator, there is no validation
			emprop.GenSchema.IsNullable = false
		}
		// a container of polymorphic values is decoded by the subType serializer of its owner, as a polymorphic value
		// is. A composed type keeps the allOf serializer, which decodes its containers itself: the subType serializer
		// would embed the members in one struct, and a member with its own UnmarshalJSON would hide the others.
		isComposed := sg.isComposition || len(sg.Schema.AllOf) > 0
		if emprop.GenSchema.IsBaseType || (emprop.GenSchema.PolyKind.IsContainer() && !isComposed) {
			sg.GenSchema.HasBaseType = true
		}
		sg.MergeResult(emprop, false)

		// when discriminated, data is accessed via a getter func, except in a tuple, where it is a public field
		if emprop.GenSchema.HasDiscriminator && !sg.IsTuple {
			emprop.GenSchema.ValueExpression += asMethod
		}

		emprop.GenSchema.Extensions = maps.Clone(emprop.Schema.Extensions)

		// set custom serializer tag
		if customTag, found := tpe.Extensions[extensions.GoCustomTag]; found {
			tagAsStr, ok := customTag.(string)
			if ok {
				emprop.GenSchema.CustomTag = tagAsStr
			} else {
				sg.diagnostics.reportf(SeverityWarning, CodeInvalidExtension, "",
					"%s extension on %q must be a string, got %v: skipped", extensions.GoCustomTag, sg.Name, customTag)
			}
		}
		if sg.tupleLen > 0 {
			// buildItems gives each inline tuple element the key P<index>. Its position is independent of x-order.
			index, err := tupleElementIndex(k, sg.tupleLen)
			if err != nil {
				return err
			}
			sg.GenSchema.Properties[index] = emprop.GenSchema
		} else {
			sg.GenSchema.Properties = append(sg.GenSchema.Properties, emprop.GenSchema)
		}
	}
	if sg.tupleLen == 0 {
		sort.Sort(sg.GenSchema.Properties)
	}

	return nil
}

func tupleElementIndex(key string, tupleLen int) (int, error) {
	suffix, ok := strings.CutPrefix(key, tupleElementPrefix)
	index, err := strconv.Atoi(suffix)
	if !ok || err != nil || suffix != strconv.Itoa(index) {
		return 0, fmt.Errorf("unexpected tuple property key %q", key)
	}
	if index < 0 || index >= tupleLen {
		return 0, fmt.Errorf("tuple property key %q out of range for length %d", key, tupleLen)
	}

	return index, nil
}

//nolint:gocognit,gocyclo,cyclop,maintidx // maintainers: refactor
func (sg *schemaGenContext) buildAdditionalProperties() error {
	// an object without properties may imply "additionalProperties: {}", as the type resolver does: with
	// minProperties or maxProperties, --with-object-as-map or x-go-map.
	sg.Schema.AdditionalProperties = impliedAdditionalProperties(&sg.Schema, sg.TypeResolver.objectAsMap)
	if sg.Schema.AdditionalProperties == nil {
		if sg.Schema.MinProperties == nil && sg.Schema.MaxProperties == nil {
			return nil
		}

		// whenever there is a validation on min/max properties and no additionalProperties is defined,
		// we imply additionalProperties: true (corresponds to jsonschema defaults).
		sg.Schema.AdditionalProperties = &spec.SchemaOrBool{Allows: true}
	}
	addp := *sg.Schema.AdditionalProperties

	wantsAdditional := addp.Schema != nil || addp.Allows
	sg.GenSchema.HasAdditionalProperties = wantsAdditional
	if !wantsAdditional {
		return nil
	}

	// flag swap
	if sg.GenSchema.IsComplexObject {
		sg.GenSchema.IsAdditionalProperties = true
		sg.GenSchema.IsComplexObject = false
		sg.GenSchema.IsMap = false
	}

	if addp.Schema == nil {
		// this is for AdditionalProperties:true|false
		if addp.Allows {
			// additionalProperties: true is rendered as: map[string]any. The values are any JSON value: an empty
			// schema, not an object, which --with-object-as-map would render as a map.
			addp.Schema = &spec.Schema{}
			sg.GenSchema.HasAdditionalProperties = true
			sg.GenSchema.IsComplexObject = false
			sg.GenSchema.IsMap = true

			field := sg.mapFieldName(sg.mangler.GoName(sg.Name + " additionalProperties"))
			if !sg.IsElem && !sg.IsProperty {
				sg.GenSchema.ValueExpression += "." + field
			}
			cp := sg.NewAdditionalProperty(*addp.Schema)
			cp.Name += "AdditionalProperties"
			cp.Required = false
			if err := cp.makeGenSchema(); err != nil {
				return err
			}
			sg.MergeResult(cp, false)
			sg.GenSchema.AdditionalProperties = &cp.GenSchema
			sg.GenSchema.MapField = field
		}
		return nil
	}

	flat := sg.isFlatMemberOfPolymorphic()
	if !sg.GenSchema.IsMap && (sg.GenSchema.IsAdditionalProperties && (sg.Named || flat)) {
		// we have a complex object with an AdditionalProperties schema
		field := sg.mapFieldName(sg.GenSchema.GoName)
		if flat {
			// the map is a field of the impl struct, named after the member as for additionalProperties: true
			field = sg.mapFieldName(sg.mangler.GoName(sg.Name + " additionalProperties"))
		}
		sg.GenSchema.MapField = field

		tpe, ert := sg.TypeResolver.ResolveSchema(addp.Schema, addp.Schema.Ref.String() == "", false)
		if ert != nil {
			return ert
		}

		if tpe.IsComplexObject && tpe.IsAnonymous {
			// if the AdditionalProperties is an anonymous complex object, generate a new type for it
			pg := sg.makeNewStruct(sg.makeRefName()+" Anon", *addp.Schema)
			if err := pg.makeGenSchema(); err != nil {
				return err
			}
			sg.MergeResult(pg, false)
			sg.ExtraSchemas[pg.Name] = pg.GenSchema

			sg.Schema.AdditionalProperties = withAdditional(sg.Schema.AdditionalProperties, spec.RefProperty("#/definitions/"+pg.Name))
			sg.IsVirtual = true

			comprop := sg.NewAdditionalProperty(*sg.Schema.AdditionalProperties.Schema)
			if err := comprop.makeGenSchema(); err != nil {
				return err
			}

			comprop.GenSchema.Required = true
			comprop.GenSchema.HasValidations = true

			comprop.GenSchema.ValueExpression = sg.GenSchema.ValueExpression + "." + field + "[" + comprop.KeyVar + "]"

			sg.GenSchema.AdditionalProperties = &comprop.GenSchema
			sg.GenSchema.HasAdditionalProperties = true
			sg.GenSchema.ValueExpression += "." + field

			sg.MergeResult(comprop, false)

			return nil
		}

		// this is a regular named schema for AdditionalProperties
		sg.GenSchema.ValueExpression += "." + field
		comprop := sg.NewAdditionalProperty(*addp.Schema)
		d := sg.TypeResolver.Doc
		asch, err := analysis.Schema(analysis.SchemaOpts{
			Root:     d.Spec(),
			BasePath: d.SpecFilePath(),
			Schema:   addp.Schema,
		})
		if err != nil {
			return err
		}
		comprop.Required = !asch.IsSimpleSchema && !asch.IsMap
		if err := comprop.makeGenSchema(); err != nil {
			return err
		}
		sg.MergeResult(comprop, false)
		sg.GenSchema.AdditionalProperties = &comprop.GenSchema
		sg.GenSchema.AdditionalProperties.ValueExpression = sg.GenSchema.ValueExpression + "[" + comprop.KeyVar + "]"

		values := sg.GenSchema.AdditionalProperties
		isNamedContainer := addp.Schema.Ref.String() != "" && (values.IsArray || values.IsMap) && !values.IsInterface
		if isNamedContainer {
			// a $ref to a named array or map: call its Validate method, its elements are not known here
			values.IsAliased = true
			values.HasValidations = true
		}

		// rewrite value expression for arrays and arrays of arrays in maps (rendered as map[string][][]...)
		if values.IsArray && !isNamedContainer {
			// maps of slices are where an override may take effect
			if sg.GenSchema.AdditionalProperties.Items == nil {
				return fmt.Errorf("items schema not defined for additional property in %q", sg.Name)
			}
			sg.GenSchema.AdditionalProperties.Items.IsMapNullOverride = sg.GenSchema.AdditionalProperties.IsMapNullOverride
			sg.GenSchema.AdditionalProperties.Items.ValueExpression = sg.GenSchema.ValueExpression + "[" + comprop.KeyVar + "]" + "[" + sg.GenSchema.AdditionalProperties.IndexVar + "]"
			ap := sg.GenSchema.AdditionalProperties.Items
			for ap != nil && ap.IsArray {
				ap.Items.IsMapNullOverride = ap.IsMapNullOverride
				ap.Items.ValueExpression = ap.ValueExpression + "[" + ap.IndexVar + "]"
				ap = ap.Items
			}
		}

		// lift validation
		if (sg.GenSchema.AdditionalProperties.IsComplexObject || sg.GenSchema.AdditionalProperties.IsAliased || sg.GenSchema.AdditionalProperties.Required) && !sg.GenSchema.AdditionalProperties.IsInterface && !sg.GenSchema.IsStream {
			sg.GenSchema.HasValidations = true
		}
		if sg.GenSchema.AdditionalProperties.UntypedEnumValidator != "" {
			sg.GenSchema.AdditionalProperties.HasValidations = true
			sg.GenSchema.HasValidations = true
		}
		return nil
	}

	if sg.GenSchema.IsMap && wantsAdditional {
		// this is itself an AdditionalProperties schema with some AdditionalProperties.
		// this also runs for aliased map types (with zero properties save additionalProperties)
		//
		// find out how deep this rabbit hole goes
		// descend, unwind and rewrite
		// This needs to be depth first, so it first goes as deep as it can and then
		// builds the result in reverse order.
		_, ls, err := newMapStack(sg)
		if err != nil {
			return err
		}
		return ls.Build()
	}

	if sg.GenSchema.IsAdditionalProperties && !sg.Named {
		// for an anonymous object, first build the new object
		// and then replace the current one with a $ref to the
		// new object
		newObj := sg.makeNewStruct(sg.GenSchema.Name+" P"+strconv.Itoa(sg.Index), sg.Schema)
		if err := newObj.makeGenSchema(); err != nil {
			return err
		}

		hasMapNullOverride := sg.GenSchema.IsMapNullOverride
		sg.GenSchema = GenSchema{StructTags: sg.StructTags}
		sg.Schema = *spec.RefProperty("#/definitions/" + newObj.Name)
		if err := sg.makeGenSchema(); err != nil {
			return err
		}
		sg.MergeResult(newObj, false)

		sg.GenSchema.IsMapNullOverride = hasMapNullOverride
		if sg.GenSchema.IsArray {
			sg.GenSchema.Items.IsMapNullOverride = hasMapNullOverride
		}

		sg.GenSchema.HasValidations = newObj.GenSchema.HasValidations
		sg.ExtraSchemas[newObj.Name] = newObj.GenSchema
		return nil
	}
	return nil
}

// isFlatMemberOfPolymorphic tells if sg builds an inline allOf member of a base or intermediate type. The impl struct of
// such a type holds the properties and the map of the member as its own fields: an interface cannot embed a struct.
func (sg *schemaGenContext) isFlatMemberOfPolymorphic() bool {
	return sg.isComposition && sg.Schema.Ref.String() == "" && sg.Name == "AO"+strconv.Itoa(sg.Index) &&
		sg.polymorphism.Role(sg.TypeResolver.ModelName).IsPolymorphic()
}

func (sg *schemaGenContext) makeNewStruct(name string, schema spec.Schema) *schemaGenContext {
	return sg.makeNewType(sg.uniqueTypeName(sg.newTypeName(name), &schema), schema)
}

// uniqueTypeName returns name, or a new name when another definition of the spec already has it: a definition of the
// spec, or a type hoisted from another anonymous schema, e.g. the items of a property blueprintInputs and the items
// of the property inputs of a property blueprint. The new name is name with the suffix Alt, Alt2, ... and a
// [CodeNameConflict] warning.
//
// A definition equal to schema keeps the name: the same anonymous schema, hoisted again when another definition
// builds it, e.g. a subtype that builds the properties of its base type.
func (sg *schemaGenContext) uniqueTypeName(name string, schema *spec.Schema) string {
	definitions := sg.TypeResolver.Doc.Spec().Definitions
	taken := func(candidate string) bool {
		existing, ok := definitions[candidate]

		return ok && !reflect.DeepEqual(existing, *schema)
	}
	if !taken(name) {
		return name
	}

	const firstNumbered = 2
	unique := name + "Alt"
	for n := firstNumbered; taken(unique); n++ {
		unique = name + "Alt" + strconv.Itoa(n)
	}
	sg.diagnostics.reportf(SeverityWarning, CodeNameConflict, "",
		"the type %s for an anonymous schema of %s has the name of another type: it is renamed %s",
		name, sg.TypeResolver.ModelName, unique)

	return unique
}

// newTypeName returns the Go name of a type hoisted from an anonymous schema of sg: name, prefixed with the model
// when sg is nested in it.
func (sg *schemaGenContext) newTypeName(name string) string {
	name = sg.mangler.GoName(name)
	if sg.TypeResolver.ModelName != sg.Name {
		name = sg.mangler.GoName(sg.TypeResolver.ModelName + " " + name)
	}

	return name
}

// makeNewType adds schema to the definitions of the spec under name, and returns the context that builds it as a
// named type, rendered with sg.
func (sg *schemaGenContext) makeNewType(name string, schema spec.Schema) *schemaGenContext {
	sp := sg.TypeResolver.Doc.Spec()
	if sp.Definitions == nil {
		sp.Definitions = make(spec.Definitions)
	}
	sp.Definitions[name] = schema
	sg.polymorphism.addHoisted(name, schema)
	pg := schemaGenContext{
		diagnostics:                sg.diagnostics,
		Path:                       "",
		Name:                       name,
		Receiver:                   sg.Receiver,
		IndexVar:                   "i",
		ValueExpr:                  sg.Receiver,
		Schema:                     schema,
		Required:                   false,
		Named:                      true,
		ExtraSchemas:               make(map[string]GenSchema),
		polymorphism:               sg.polymorphism,
		Container:                  sg.Container,
		IncludeValidator:           sg.IncludeValidator,
		IncludeModel:               sg.IncludeModel,
		StrictAdditionalProperties: sg.StrictAdditionalProperties,
		WantsEnumTypes:             sg.WantsEnumTypes,
		WantsDeepCopy:              sg.WantsDeepCopy, // the enclosing type calls the DeepCopy method of this one
		StructTags:                 sg.StructTags,
		stopOnNameConflict:         sg.stopOnNameConflict,
		mangler:                    sg.mangler,
		pascalize:                  sg.pascalize,
		jsonify:                    sg.jsonify,
	}
	if schema.Ref.String() == "" {
		pg.TypeResolver = sg.TypeResolver.NewWithModelName(name)
	}
	pg.GenSchema.IsVirtual = true

	sg.ExtraSchemas[name] = pg.GenSchema
	return &pg
}

func (sg *schemaGenContext) buildArray() error {
	if got := sg.TypeResolver.firstType(&sg.Schema); got != array {
		name := sg.Name
		if model := sg.TypeResolver.ModelName; model != "" && model != name {
			name = model + "." + name
		}
		if len(sg.Schema.Type) == 0 || sg.Schema.Type[0] == "" {
			return fmt.Errorf("schema %q: items requires type: array, but type is missing", name)
		}
		return fmt.Errorf("schema %q: items requires type: array, got type %q", name, got)
	}

	tpe, err := sg.TypeResolver.ResolveSchema(sg.Schema.Items.Schema, true, false)
	if err != nil {
		return err
	}

	// an inline enum of items with a defined type: hoist it as a new type, and refer to it
	inferred := sg.enumItemsPrefix // the prefix of the constants of an inline enum of items
	if inferred == "" {
		inferred = sg.ownerTypeName() + "Items"
	}
	enumType, isEnumType, err := sg.enumTypeName(sg.Schema.Items.Schema, &tpe, sg.Name+".items", inferred)
	if err != nil {
		return err
	}
	if isEnumType {
		field, err := sg.makeNewEnumType(enumType, inferred, *sg.Schema.Items.Schema)
		if err != nil {
			return err
		}
		sg.Schema.Items = withItems(sg.Schema.Items, field)

		return sg.makeGenSchema()
	}

	// check if the element is a complex object, if so generate a new type for it
	if tpe.IsComplexObject && tpe.IsAnonymous {
		pg := sg.makeNewStruct(sg.makeRefName()+" items"+strconv.Itoa(sg.Index), *sg.Schema.Items.Schema)
		if err := pg.makeGenSchema(); err != nil {
			return err
		}
		sg.MergeResult(pg, false)
		sg.ExtraSchemas[pg.Name] = pg.GenSchema
		sg.Schema.Items = withItems(sg.Schema.Items, spec.RefProperty("#/definitions/"+pg.Name))
		sg.IsVirtual = true
		return sg.makeGenSchema()
	}

	// create the generation schema for items
	elProp := sg.NewSliceBranch(sg.Schema.Items.Schema)

	// when building a slice of maps, the map item is not required
	// items from maps of aliased or nullable type remain required

	// NOTE(fredbi): since this is reset below, this Required = true serves the obscure purpose
	// of indirectly lifting validations from the slice. This is carried out differently now.
	// elProp.Required = true

	if err := elProp.makeGenSchema(); err != nil {
		return err
	}

	sg.MergeResult(elProp, false)

	// only a flat array of a base type is read through an accessor: a deeper array is a container, decoded by its owner
	// like a map
	sg.GenSchema.IsBaseType = elProp.GenSchema.IsBaseType && !elProp.GenSchema.IsArray
	// ItemsEnum is the enum of the innermost items, through nested arrays: every depth calls the same
	// validate<Name>ItemsEnum helper.
	sg.GenSchema.ItemsEnum = elProp.GenSchema.Enum
	nestedItemsEnum := len(sg.GenSchema.ItemsEnum) == 0 && elProp.GenSchema.IsArray && len(elProp.GenSchema.ItemsEnum) > 0
	if nestedItemsEnum {
		sg.GenSchema.ItemsEnum = elProp.GenSchema.ItemsEnum
	}
	elProp.GenSchema.Suffix = "Items"

	elProp.GenSchema.IsNullable = tpe.IsNullable && !tpe.HasDiscriminator
	elProp.GenSchema.IsNullableSet = tpe.IsNullableSet
	if elProp.GenSchema.IsNullable {
		sg.GenSchema.GoType = "[]*" + elProp.GenSchema.GoType
	} else {
		sg.GenSchema.GoType = "[]" + elProp.GenSchema.GoType
	}
	if sg.GenSchema.ElemType != nil {
		// the element is a pointer when the slice says so: the template picks validate.UniqueScalarPointerItems from it
		sg.GenSchema.ElemType.IsNullable = elProp.GenSchema.IsNullable
	}

	sg.GenSchema.IsArray = true

	schemaCopy := elProp.GenSchema

	schemaCopy.Required = false
	if tpe.IsBaseType && strings.HasSuffix(sg.GenSchema.ValueExpression, asMethod) && schemaCopy.ValueExpression == sg.ValueExpr+"["+sg.IndexVar+"]" {
		// Polymorphic arrays expose their backing field through a getter. Keep
		// the getter when validating an individual element as well.
		schemaCopy.ValueExpression = sg.GenSchema.ValueExpression + "[" + sg.IndexVar + "]"
	}

	// validations of items
	// include format validation, excluding binary and base64 format validation
	hv := hasValidations(sg.Schema.Items.Schema, false) || hasFormatValidation(schemaCopy.resolvedType)

	// base types of polymorphic types must be validated
	// NOTE: IsNullable is not useful to figure out a validation: we use Refed and IsAliased below instead
	if hv || elProp.GenSchema.IsBaseType {
		schemaCopy.HasValidations = true
	}

	if delegatesValidation(&elProp.Schema, &elProp.GenSchema) {
		schemaCopy.HasValidations = true
	}

	if elProp.GenSchema.UntypedEnumValidator != "" {
		schemaCopy.HasValidations = true
	}

	// lift validations
	sg.GenSchema.HasValidations = sg.GenSchema.HasValidations || schemaCopy.HasValidations
	sg.GenSchema.HasSliceValidations = sg.Schema.Validations().HasArrayValidations() || sg.Schema.Validations().HasEnum()

	// prevents bubbling custom formatter flag
	sg.GenSchema.IsCustomFormatter = false

	sg.GenSchema.Items = &schemaCopy
	switch {
	case nestedItemsEnum:
		sg.GenSchema.ItemsEnumSchema = schemaCopy.ItemsEnumSchema
	case len(sg.GenSchema.ItemsEnum) > 0:
		sg.GenSchema.ItemsEnumSchema = &schemaCopy
	}
	if sg.Named {
		sg.GenSchema.AliasedType = sg.GenSchema.GoType
	}

	return nil
}

func (sg *schemaGenContext) buildItems() error {
	if sg.Schema.Items == nil {
		// in swagger, arrays MUST have an items schema
		return nil
	}

	// in Items spec, we have either Schema (array) or Schemas (tuple)
	presentsAsSingle := sg.Schema.Items.Schema != nil
	if presentsAsSingle && sg.Schema.AdditionalItems != nil { // unsure if this a valid of invalid schema
		return fmt.Errorf("single schema (%s) can't have additional items", sg.Name)
	}
	if presentsAsSingle {
		return sg.buildArray()
	}

	// This is a tuple, build a new model that represents this
	if sg.Named {
		sg.GenSchema.Name = sg.Name
		sg.GenSchema.GoType = sg.TypeResolver.goTypeName(sg.Name)
		for i, sch := range sg.Schema.Items.Schemas {
			s := sch
			elProp := sg.NewTupleElement(&s, i)

			if s.Ref.String() == "" {
				tpe, err := sg.TypeResolver.ResolveSchema(&s, s.Ref.String() == "", true)
				if err != nil {
					return err
				}
				if tpe.IsComplexObject && tpe.IsAnonymous {
					// if the tuple element is an anonymous complex object, build a new type for it
					pg := sg.makeNewStruct(sg.makeRefName()+" Items"+strconv.Itoa(i), s)
					if err := pg.makeGenSchema(); err != nil {
						return err
					}
					elProp.Schema = *spec.RefProperty("#/definitions/" + pg.Name)
					elProp.MergeResult(pg, false)
					elProp.ExtraSchemas[pg.Name] = pg.GenSchema
				}
			}

			if err := elProp.makeGenSchema(); err != nil {
				return err
			}
			if elProp.GenSchema.IsInterface || elProp.GenSchema.IsStream {
				elProp.GenSchema.HasValidations = false
			}
			sg.MergeResult(elProp, false)

			elProp.GenSchema.Name = "p" + strconv.Itoa(i)
			elProp.GenSchema.GoName = goident.ExportName("P"+strconv.Itoa(i), false, sg.mangler)
			sg.GenSchema.Properties = append(sg.GenSchema.Properties, elProp.GenSchema)
			sg.GenSchema.IsTuple = true
		}
		return nil
	}

	// for an anonymous object, first build the new object
	// and then replace the current one with a $ref to the
	// new tuple object
	var sch spec.Schema
	sch.Typed("object", "")
	sch.Properties = make(map[string]spec.Schema, len(sg.Schema.Items.Schemas))
	for i, v := range sg.Schema.Items.Schemas {
		name := tupleElementPrefix + strconv.Itoa(i)
		sch.Required = append(sch.Required, name)
		sch.Properties[name] = v
	}
	sch.AdditionalItems = sg.Schema.AdditionalItems
	tup := sg.makeNewStruct(sg.GenSchema.Name+"Tuple"+strconv.Itoa(sg.Index), sch)
	tup.IsTuple = true
	tup.tupleLen = len(sg.Schema.Items.Schemas)
	if err := tup.makeGenSchema(); err != nil {
		return err
	}
	tup.GenSchema.IsTuple = true
	tup.GenSchema.IsComplexObject = false
	tup.GenSchema.Title = tup.GenSchema.Name + " a representation of an anonymous Tuple type"
	tup.GenSchema.Description = ""
	sg.ExtraSchemas[tup.Name] = tup.GenSchema

	sg.Schema = *spec.RefProperty("#/definitions/" + tup.Name)
	if err := sg.makeGenSchema(); err != nil {
		return err
	}
	sg.MergeResult(tup, false)
	return nil
}

func (sg *schemaGenContext) buildAdditionalItems() error {
	wantsAdditionalItems := sg.Schema.AdditionalItems != nil &&
		(sg.Schema.AdditionalItems.Allows || sg.Schema.AdditionalItems.Schema != nil)

	sg.GenSchema.HasAdditionalItems = wantsAdditionalItems
	if wantsAdditionalItems {
		// check if the element is a complex object, if so generate a new type for it
		tpe, err := sg.TypeResolver.ResolveSchema(sg.Schema.AdditionalItems.Schema, true, true)
		if err != nil {
			return err
		}
		if tpe.IsComplexObject && tpe.IsAnonymous {
			pg := sg.makeNewStruct(sg.makeRefName()+" Items", *sg.Schema.AdditionalItems.Schema)
			if err := pg.makeGenSchema(); err != nil {
				return err
			}
			sg.Schema.AdditionalItems = withAdditional(sg.Schema.AdditionalItems, spec.RefProperty("#/definitions/"+pg.Name))
			pg.GenSchema.HasValidations = true
			sg.MergeResult(pg, false)
			sg.ExtraSchemas[pg.Name] = pg.GenSchema
		}

		it := sg.NewAdditionalItems(sg.Schema.AdditionalItems.Schema)
		// if AdditionalItems are themselves arrays, bump the index var
		if tpe.IsArray {
			it.IndexVar += "i"
		}

		if tpe.IsInterface {
			it.Untyped = true
		}

		if err := it.makeGenSchema(); err != nil {
			return err
		}

		// lift validations when complex is not anonymous or ref'ed
		if (tpe.IsComplexObject || it.Schema.Ref.String() != "") && !tpe.IsInterface && !tpe.IsStream {
			it.GenSchema.HasValidations = true
		}

		sg.MergeResult(it, true)
		sg.GenSchema.AdditionalItems = &it.GenSchema
	}
	return nil
}

func (sg *schemaGenContext) buildXMLNameWithTags() error {
	// render some "xml" struct tag under one the following conditions:
	// - consumes/produces in spec contains xml
	// - struct tags CLI option contains xml
	// - XML object present in spec for this schema
	if sg.WithXML || slices.Contains(sg.StructTags, "xml") || sg.Schema.XML != nil {
		sg.GenSchema.XMLName = cmp.Or(sg.specName, sg.Name)

		if sg.Schema.XML != nil {
			if sg.Schema.XML.Name != "" {
				sg.GenSchema.XMLName = sg.Schema.XML.Name
			}
			if sg.Schema.XML.Attribute {
				sg.GenSchema.XMLName += ",attr"
			}
		}
	}
	return nil
}

func (sg *schemaGenContext) shortCircuitNamedRef() (bool, error) {
	// This if block ensures that a struct gets
	// rendered with the ref as embedded ref.
	//
	// NOTE: this assumes that all $ref point to a definition,
	// i.e. the spec is canonical, as guaranteed by minimal flattening.
	//
	if !sg.Named || sg.Schema.Ref.String() == "" {
		return false, nil
	}

	// Simple aliased types (arrays, maps and primitives), and external types
	//
	// Before deciding to make a struct with a composition branch (below),
	// check if the $ref points to a simple type, a polymorphic (base) type or an external type (x-go-type) that is not
	// an object.
	//
	// If this is the case, just realias this type, without creating a struct.
	//
	// In templates this case is identified by .IsSuperAlias = true
	asch, era := analysis.Schema(analysis.SchemaOpts{
		Root:     sg.TypeResolver.Doc.Spec(),
		BasePath: sg.TypeResolver.Doc.SpecFilePath(),
		Schema:   &sg.Schema,
	})
	if era != nil {
		return false, era
	}

	externalRef, ert := classifyExternalRef(sg.TypeResolver.Doc.Spec(), &sg.Schema)
	if ert != nil {
		return false, ert
	}

	isSimple := asch.IsArray || asch.IsMap || asch.IsKnownType || asch.IsBaseType
	if externalRef != externalRefStruct && (isSimple || externalRef == externalRefAlias) {
		tpx, ers := sg.TypeResolver.ResolveSchema(&sg.Schema, false, true)
		if ers != nil {
			return false, ers
		}
		tpe := resolvedType{}
		tpe.IsMap = asch.IsMap
		tpe.IsArray = asch.IsArray
		tpe.IsPrimitive = asch.IsKnownType

		tpe.IsAliased = true
		tpe.AliasedType = ""
		tpe.IsComplexObject = false
		tpe.IsAnonymous = false
		tpe.IsCustomFormatter = false
		tpe.IsBaseType = tpx.IsBaseType

		// the Go type of the target: its definition, or the type set by x-go-type, which has no generated definition
		tpe.GoType = tpx.GoType
		tpe.Pkg = tpx.Pkg
		tpe.PkgAlias = tpx.PkgAlias

		tpe.IsNullable = tpx.IsNullable
		tpe.IsNullableSet = tpx.IsNullableSet
		tpe.IsInterface = tpx.IsInterface
		tpe.IsStream = tpx.IsStream
		tpe.IsEmbedded = tpx.IsEmbedded

		tpe.SwaggerType = tpx.SwaggerType
		sch := spec.Schema{}
		name := sg.newTypeName(sg.Name)
		definitions := sg.TypeResolver.Doc.Spec().Definitions
		definition, isDefinition := definitions[name]
		pg := sg.makeNewType(name, sch)
		if isDefinition {
			// makeNewType wrote the empty schema over the definition: the types planned next resolve their $ref to it
			definitions[name] = definition
		}
		if err := pg.makeGenSchema(); err != nil {
			return true, err
		}
		sg.MergeResult(pg, true)
		sg.GenSchema = pg.GenSchema
		sg.GenSchema.resolvedType = tpe
		sg.GenSchema.IsSuperAlias = true
		sg.GenSchema.IsBaseType = tpe.IsBaseType

		return true, nil
	}

	// Aliased object: use golang struct composition.
	// Covers case of a type redefinition like:
	// thistype:
	//   $ref: #/definitions/othertype
	//
	// This is rendered as a struct with type field, i.e. :
	// Alias struct {
	//		AliasedType
	// }
	//
	// In templates, the schema is composed like AllOf.
	nullableOverride := sg.GenSchema.IsNullable

	tpe := resolvedType{}
	tpe.GoType = sg.TypeResolver.goTypeName(sg.Name)
	tpe.Pkg = sg.TypeResolver.definitionPkg
	tpe.SwaggerType = "object"
	tpe.IsComplexObject = true
	tpe.IsMap = false
	tpe.IsArray = false
	tpe.IsAnonymous = false
	tpe.IsNullable = sg.TypeResolver.isNullable(&sg.Schema)

	branch := sg.NewCompositionBranch(sg.Schema, 0)
	if err := branch.makeGenSchema(); err != nil {
		return true, err
	}
	sg.GenSchema.resolvedType = tpe
	sg.GenSchema.IsNullable = sg.GenSchema.IsNullable || nullableOverride
	// prevent format from bubbling up in composed type
	branch.GenSchema.IsCustomFormatter = false

	sg.MergeResult(branch, true)

	tpx, ers := sg.TypeResolver.ResolveSchema(&sg.Schema, false, true)
	if ers != nil {
		return false, ers
	}
	// we don't know the actual validation status yet. So assume true,
	// unless we can infer that no Validate() method will be present
	branch.GenSchema.HasValidations = !tpx.IsInterface && !tpx.IsStream && !tpx.SkipExternalValidation
	branch.GenSchema.IsStrictExternal = sg.StrictAdditionalProperties && isClosedExternalRef(sg.TypeResolver.Doc.Spec(), &sg.Schema)
	sg.GenSchema.AllOf = append(sg.GenSchema.AllOf, branch.GenSchema)

	// Promoted methods take and return the embedded type, so the wrapper needs its own DeepCopy and DeepCopyInto.
	sg.GenSchema.WantsDeepCopy = branch.GenSchema.WantsDeepCopy

	sg.markYAMLInline([]int{0}, []spec.Schema{sg.Schema})

	return true, nil
}

func (sg *schemaGenContext) buildAliased() error {
	if !sg.GenSchema.IsPrimitive && !sg.GenSchema.IsMap && !sg.GenSchema.IsArray && !sg.GenSchema.IsInterface {
		return nil
	}

	if sg.GenSchema.IsPrimitive {
		if sg.GenSchema.SwaggerType == "string" && sg.GenSchema.SwaggerFormat == "" {
			sg.GenSchema.IsAliased = sg.GenSchema.GoType != sg.GenSchema.SwaggerType
		}
		if sg.GenSchema.IsNullable && sg.Named {
			sg.GenSchema.IsNullable = false
		}
	}

	if sg.GenSchema.IsInterface {
		sg.GenSchema.IsAliased = sg.GenSchema.GoType != iface
	}

	if sg.GenSchema.IsMap {
		sg.GenSchema.IsAliased = !strings.HasPrefix(sg.GenSchema.GoType, "map[")
	}

	if sg.GenSchema.IsArray {
		sg.GenSchema.IsAliased = !strings.HasPrefix(sg.GenSchema.GoType, "[]")
	}
	return nil
}

// ownerTypeName returns the Go name of the type that the properties of sg go into: the type of sg, or the type an
// allOf member or an operation body is merged into.
func (sg *schemaGenContext) ownerTypeName() string {
	if sg.typeName != "" {
		return sg.typeName
	}

	return sg.newTypeName(sg.makeRefName())
}

func (sg schemaGenContext) makeRefName() string {
	// figure out a longer name for deconflicting anonymous models.
	// This is used when makeNewStruct() is followed by the creation of a new ref to definitions
	if sg.UseContainerInName && sg.Container != sg.Name {
		return sg.Container + sg.mangler.GoName(sg.Name)
	}
	return sg.Name
}

func (sg *schemaGenContext) derefMapElement(outer *GenSchema, _ *GenSchema, elem *GenSchema) {
	derefType := strings.TrimPrefix(elem.GoType, "*")

	if outer.IsAliased {
		nesting := strings.TrimSuffix(strings.TrimSuffix(outer.AliasedType, elem.GoType), "*")
		outer.AliasedType = nesting + derefType
		outer.GoType = derefType
	} else {
		nesting := strings.TrimSuffix(strings.TrimSuffix(outer.GoType, elem.GoType), "*")
		outer.GoType = nesting + derefType
	}

	elem.GoType = derefType
}

func (sg *schemaGenContext) checkNeedsPointer(outer *GenSchema, sch *GenSchema, elem *GenSchema) {
	derefType := strings.TrimPrefix(elem.GoType, "*")
	switch {
	case outer.IsAliased && !strings.HasSuffix(outer.AliasedType, "*"+derefType):
		// override nullability of map of primitive elements: render element of aliased or anonymous map as a pointer
		outer.AliasedType = strings.TrimSuffix(outer.AliasedType, derefType) + "*" + derefType
	case sch != nil:
		// nullable primitive
		if sch.IsAnonymous && !strings.HasSuffix(outer.GoType, "*"+derefType) {
			sch.GoType = strings.TrimSuffix(sch.GoType, derefType) + "*" + derefType
		}
	case outer.IsAnonymous && !strings.HasSuffix(outer.GoType, "*"+derefType):
		outer.GoType = strings.TrimSuffix(outer.GoType, derefType) + "*" + derefType
	}
}

// buildMapOfNullable equalizes the nullablity status for aliased and anonymous maps of simple things,
// with the nullability of its innermost element.
//
// NOTE: at the moment, we decide to align the type of the outer element (map) to the type of the inner element
// The opposite could be done and result in non nullable primitive elements. If we do so, the validation
// code needs to be adapted by removing IsZero() and Required() calls in codegen.
func (sg *schemaGenContext) buildMapOfNullable(sch *GenSchema) {
	outer := &sg.GenSchema
	if sch == nil {
		sch = outer
	}
	if sch.IsMap && (outer.IsAliased || outer.IsAnonymous) {
		elem := sch.AdditionalProperties
		for elem != nil {
			if elem.IsPrimitive && elem.IsNullable {
				sg.checkNeedsPointer(outer, nil, elem)
			} else if elem.IsArray {
				// override nullability of array of primitive elements:
				// render element of aliased or anonyous map as a pointer
				it := elem.Items
				for it != nil {
					switch {
					case it.IsPrimitive && it.IsNullable:
						sg.checkNeedsPointer(outer, sch, it)
					case it.IsMap:
						sg.buildMapOfNullable(it)
					case !it.IsPrimitive && !it.IsArray && it.IsComplexObject && it.IsNullable:
						// structs in map are not rendered as pointer by default
						// unless some x-nullable overrides says so
						_, forced := it.Extensions[extensions.Nullable]
						if !forced {
							_, forced = it.Extensions[extensions.IsNullable]
						}
						if !forced {
							sg.derefMapElement(outer, sch, it)
						}
					}
					it = it.Items
				}
			}
			elem = elem.AdditionalProperties
		}
	}
}

//nolint:gocognit,gocyclo,cyclop,maintidx // maintainers: refactor
func (sg *schemaGenContext) makeGenSchema() error {
	sg.inlineAllOfMembers()

	sg.GenSchema.Example = ""
	if sg.Schema.Example != nil {
		data, err := sg.jsonify(sg.Schema.Example)
		if err != nil {
			return err
		}
		// Deleting the unnecessary double quotes for string types
		// otherwise the generate spec will generate as "\"foo\""
		sg.GenSchema.Example = strings.Trim(data, "\"")
	}
	sg.GenSchema.ExternalDocs = trimExternalDoc(sg.Schema.ExternalDocs)
	sg.GenSchema.Extensions = maps.Clone(sg.Schema.Extensions)
	sg.GenSchema.IsExported = true
	sg.GenSchema.Path = sg.Path
	sg.GenSchema.IndexVar = sg.IndexVar
	sg.GenSchema.Location = body
	sg.GenSchema.KeyVar = sg.KeyVar
	sg.GenSchema.OriginalName = cmp.Or(sg.specName, sg.Name)
	sg.GenSchema.Name = sg.GoName()
	sg.GenSchema.Title = sg.Schema.Title
	sg.GenSchema.Description = trimBOM(sg.Schema.Description)
	sg.GenSchema.ReceiverName = sg.Receiver
	sg.GenSchema.sharedValidations = sg.schemaValidations()
	sg.GenSchema.ReadOnly = sg.Schema.ReadOnly
	sg.GenSchema.IncludeValidator = sg.IncludeValidator
	sg.GenSchema.IncludeModel = sg.IncludeModel
	sg.GenSchema.StrictAdditionalProperties = sg.StrictAdditionalProperties
	sg.GenSchema.Default = sg.Schema.Default
	sg.GenSchema.StructTags = sg.StructTags
	sg.GenSchema.ExtraImports = make(map[string]string)
	sg.GenSchema.WantsRootedErrorPath = sg.WantsRootedErrorPath
	sg.GenSchema.WantsStringer = sg.WantsStringer
	sg.GenSchema.WantsGetters = sg.WantsGetters
	sg.GenSchema.IsElem = sg.IsElem
	sg.GenSchema.IsProperty = sg.IsProperty
	sg.GenSchema.GoName = goident.SchemaName(&sg.Schema, sg.Name, sg.mangler)
	if sg.goName != "" {
		sg.GenSchema.GoName = sg.goName
	}
	sg.GenSchema.ValueExpression = sg.ValueExpr

	outer := sg.owner
	sg.owner = sg.childrenOwner()
	defer sg.setOwnerAndKind(outer)

	if err := sg.liftSingleRefAllOfChildren(); err != nil {
		return err
	}

	// a definition lifted to a $ref renders as the $ref, below
	if e := sg.liftSpecialAllOf(); e != nil {
		return e
	}
	nullableOverride := sg.GenSchema.IsNullable

	var err error
	returns, err := sg.shortCircuitNamedRef()
	if err != nil {
		return err
	}
	if returns {
		// short circuited on a resolved $ref
		return nil
	}

	if sg.Container == "" {
		sg.Container = sg.GenSchema.Name
	}
	if e := sg.buildAllOf(); e != nil {
		return e
	}

	var tpe resolvedType
	if sg.Untyped {
		tpe, err = sg.TypeResolver.ResolveSchema(nil, !sg.Named, sg.IsTuple || sg.Required || sg.GenSchema.Required)
	} else {
		tpe, err = sg.TypeResolver.ResolveSchema(&sg.Schema, !sg.Named, sg.IsTuple || sg.Required || sg.GenSchema.Required)
	}
	if err != nil {
		return err
	}

	tpe.IsNullable = tpe.IsNullable || nullableOverride
	sg.GenSchema.resolvedType = tpe
	sg.GenSchema.IsBaseType = tpe.IsBaseType
	sg.GenSchema.UntypedEnumValidator = sg.refUntypedEnumValidator(tpe)

	// an interface (any) does not render its enum: only check the others
	if !tpe.IsInterface {
		if errEnum := checkEnum(sg.TypeResolver.formats, &sg.Schema); errEnum != nil {
			return fmt.Errorf("schema %q: %w", sg.Name, errEnum)
		}
		owner := sg.Name
		if model := sg.TypeResolver.ModelName; model != "" && model != owner {
			owner = model + "." + owner // as the enum declarations name it, e.g. Pet.status
		}
		warnInvalidValues(sg.diagnostics, sg.TypeResolver.Doc, sg.TypeResolver.formats, owner, &sg.Schema)
	}
	sg.GenSchema.HasDiscriminator = tpe.HasDiscriminator

	// include format validations, excluding binary
	sg.GenSchema.HasValidations = sg.GenSchema.HasValidations || hasFormatValidation(tpe)

	// include context validations: a $ref to the Go type of a format has no ContextValidate method
	refersToFormat := sg.Schema.Ref.String() != "" && tpe.IsFormatType()
	sg.GenSchema.HasContextValidations = sg.GenSchema.HasContextValidations || hasContextValidations(&sg.Schema) && !tpe.IsInterface && !tpe.IsStream && !tpe.SkipExternalValidation && !refersToFormat

	// usage of a polymorphic base type is rendered with getter funcs on private properties.
	// In the case of aliased types, the value expression remains unchanged to the receiver.
	// Only an array that is a property of its owner has an accessor: an array in a map or in another array has none,
	// nor has a $ref to a named array, which is a public field.
	if tpe.IsArray && tpe.ElemType != nil && tpe.ElemType.IsBaseType && sg.GenSchema.ValueExpression != sg.GenSchema.ReceiverName &&
		sg.IsProperty && !sg.IsElem && sg.Schema.Ref.String() == "" {
		sg.GenSchema.ValueExpression += asMethod
	}

	if tpe.IsExternal { // anonymous external types
		extType, pkg, alias := sg.TypeResolver.knownDefGoType(sg.GenSchema.Name, sg.Schema, sg.TypeResolver.goTypeName)
		if pkg != "" && alias != "" {
			sg.GenSchema.ExtraImports[alias] = pkg
		}

		if !tpe.IsEmbedded {
			sg.GenSchema.resolvedType = tpe
			sg.GenSchema.Required = sg.Required
			// assume we validate everything but interface and io.Reader - validation may be disabled by using the noValidation hint
			sg.GenSchema.HasValidations = !tpe.IsInterface && !tpe.IsStream && !tpe.SkipExternalValidation
			sg.GenSchema.IsAliased = sg.GenSchema.HasValidations && !tpe.isFormatType(extType)

			sg.diagnostics.reportf(SeverityHint, CodeExternalType, "",
				"type %s is external, with inferred spec type %s, referred to as %s", sg.GenSchema.Name, sg.GenSchema.GoType, extType)
			sg.GenSchema.GoType = extType
			sg.GenSchema.AliasedType = extType

			// short circuit schema building for external types
			return nil
		}
		// maintainers: handle case for embedded types as anonymous definitions
		return errors.New("ERROR: inline definitions embedded types are not supported")
	}

	if e := sg.buildAdditionalProperties(); e != nil {
		return e
	}
	if sg.GenSchema.MapField == "" && sg.GenSchema.AdditionalProperties != nil {
		// a map type, e.g. an allOf member with only additionalProperties: the field takes the name of its values
		sg.GenSchema.MapField = sg.GenSchema.AdditionalProperties.GoName
	}
	if keys := sg.GenSchema.UndeclaredKeys; keys != nil && !keys.Reject && sg.GenSchema.AdditionalProperties != nil {
		// an allOf with a map of its own (see [schemaGenContext.markMemberKeys]): the map keeps the undeclared keys
		keys.Field = sg.GenSchema.MapField
		if !sg.GenSchema.IsExported {
			keys.Field += "Field" // as schemaBody names it
		}
		keys.Value = sg.GenSchema.AdditionalProperties
	}

	// rewrite value expression from top-down
	cur := &sg.GenSchema
	for cur.AdditionalProperties != nil {
		cur.AdditionalProperties.ValueExpression = cur.ValueExpression + "[" + cur.AdditionalProperties.KeyVar + "]"
		cur = cur.AdditionalProperties
	}

	prev := sg.GenSchema
	if sg.Untyped {
		tpe, err = sg.TypeResolver.ResolveSchema(nil, !sg.Named, sg.Named || sg.IsTuple || sg.Required || sg.GenSchema.Required)
	} else {
		tpe, err = sg.TypeResolver.ResolveSchema(&sg.Schema, !sg.Named, sg.Named || sg.IsTuple || sg.Required || sg.GenSchema.Required)
	}
	if err != nil {
		return err
	}
	tpe.IsNullable = tpe.IsNullable || nullableOverride
	sg.GenSchema.resolvedType = tpe
	sg.GenSchema.IsComplexObject = prev.IsComplexObject
	sg.GenSchema.IsMap = prev.IsMap
	sg.GenSchema.IsAdditionalProperties = prev.IsAdditionalProperties
	sg.GenSchema.IsBaseType = sg.GenSchema.HasDiscriminator
	sg.GenSchema.IsElem = prev.IsElem
	sg.GenSchema.IsProperty = prev.IsProperty

	if err := sg.buildProperties(); err != nil {
		return err
	}

	if err := sg.buildXMLNameWithTags(); err != nil {
		return err
	}

	if err := sg.buildAdditionalItems(); err != nil {
		return err
	}

	if err := sg.buildItems(); err != nil {
		return err
	}

	if err := sg.buildAliased(); err != nil {
		return err
	}

	sg.buildMapOfNullable(nil)

	// extra serializers & interfaces

	// generate MarshalBinary for:
	// - tuple
	// - struct
	// - map
	// - aliased primitive of a formatter type which is not a stringer
	//
	// but not for:
	// - any
	// - io.Reader
	//
	// When this changes, check the names reserved for the properties in [schemaGenContext.typeMethods].
	gs := sg.GenSchema
	sg.GenSchema.WantsMarshalBinary = !gs.IsInterface && !gs.IsStream && !gs.IsBaseType &&
		(gs.IsTuple || gs.IsComplexObject || gs.IsAdditionalProperties || (gs.IsPrimitive && gs.IsAliased && gs.IsCustomFormatter && !gs.IsStringFormat()))

	// generate a fmt.Stringer String() method when the --with-stringer option is set.
	// This opt-in renders the model field values (as JSON) rather than the Go syntax
	// representation, so that pointer properties show their value, not their address.
	// Restricted to the struct/tuple/map shapes that use a pointer receiver, mirroring
	// MarshalBinary (see issue #872).
	sg.GenSchema.WantsStringer = sg.WantsStringer && !gs.IsInterface && !gs.IsStream && !gs.IsBaseType &&
		(gs.IsTuple || gs.IsComplexObject || gs.IsAdditionalProperties)

	// generate a Get<Field> method for each property when the --generate-getters option is set.
	// Restricted to the struct/tuple/map shapes that use a pointer receiver, mirroring
	// WantsStringer/WantsMarshalBinary (see issue #872). Base types are skipped because
	// they already expose getters via the polymorphic path.
	sg.GenSchema.WantsGetters = sg.WantsGetters && !gs.IsInterface && !gs.IsStream && !gs.IsBaseType &&
		(gs.IsTuple || gs.IsComplexObject || gs.IsAdditionalProperties)

	// generate the DeepCopy and DeepCopyInto methods when the --with-deep-copy option is set: on structs, tuples, named
	// slices and maps, and on the private struct of a base type. Primitives and enums copy by assignment.
	//
	// When this changes, check the names reserved for the properties in [schemaGenContext.typeMethods].
	sg.GenSchema.WantsDeepCopy = sg.WantsDeepCopy && !gs.IsInterface && !gs.IsStream && !gs.IsSuperAlias && !gs.IsEmbedded &&
		(gs.IsTuple || gs.IsComplexObject || gs.IsAdditionalProperties || gs.IsArray || gs.IsMap || gs.IsBaseType || gs.isBytes())

	sg.GenSchema.IsEnumCI = (sg.WantsEnumCI && sg.Schema.Validations().HasEnum()) || tpe.IsEnumCI

	return nil
}

func goName(sch *spec.Schema, orig string) string {
	name, _ := sch.Extensions.GetString(extensions.GoName)
	if name != "" {
		return name
	}
	return orig
}

func hasContextValidations(model *spec.Schema) bool {
	// always assume ref needs context validate
	// maintainers: find a way to determine ref needs context validate or not
	if model.ReadOnly || model.Ref.String() != "" {
		return true
	}
	return false
}

func hasValidations(model *spec.Schema, isRequired bool) bool {
	if isRequired {
		return true
	}

	v := model.Validations()
	if v.HasNumberValidations() || v.HasStringValidations() || v.HasArrayValidations() || v.HasEnum() || v.HasObjectValidations() {
		return true
	}

	// since this was added to deal with discriminator, we'll fix this when testing discriminated types
	if len(model.Properties) > 0 && model.Discriminator == "" {
		return true
	}

	// lift validations from allOf branches
	for _, s := range model.AllOf {
		schema := s
		if s.Ref.String() != "" || hasValidations(&schema, false) {
			return true
		}
	}

	return false
}

func hasFormatValidation(tpe resolvedType) bool {
	if tpe.IsCustomFormatter && !tpe.IsStream && !tpe.IsBase64 && !tpe.IsBinary {
		return true
	}
	if tpe.IsArray && tpe.ElemType != nil {
		return hasFormatValidation(*tpe.ElemType)
	}
	return false
}

func mergeValidation(other *schemaGenContext) bool {
	// NOTE: NeesRequired and NeedsValidation are deprecated
	if other.GenSchema.AdditionalProperties != nil && other.GenSchema.AdditionalProperties.HasValidations {
		return true
	}
	if other.GenSchema.AdditionalItems != nil && other.GenSchema.AdditionalItems.HasValidations {
		return true
	}
	for _, sch := range other.GenSchema.AllOf {
		if sch.HasValidations {
			return true
		}
	}
	return other.GenSchema.HasValidations
}

// hasUntypedEnum tells if gs is an interface (any) with an enum: the only validation that applies to a value of any
// type. Its other validations depend on the type of the value, and are dropped.
func hasUntypedEnum(gs *GenSchema) bool {
	return gs.IsInterface && !gs.IsStream && (len(gs.Enum) > 0 || gs.UntypedEnumValidator != "")
}

// refUntypedEnumValidator returns the function that checks the values of a $ref to a definition that is an interface
// (any) with an enum, or empty when the schema is no such $ref. tpe is the type the $ref resolves to.
func (sg *schemaGenContext) refUntypedEnumValidator(tpe resolvedType) string {
	if sg.Schema.Ref.String() == "" || !tpe.IsInterface || tpe.IsStream || tpe.IsExternal {
		return ""
	}

	target, err := spec.ResolveRef(sg.TypeResolver.Doc.Spec(), &sg.Schema.Ref)
	if err != nil || target == nil || len(target.Enum) == 0 {
		return ""
	}

	return untypedEnumValidator(tpe.GoType)
}

// withItems returns a copy of items with schema as its single schema. The schema being built shares its Items with the
// spec: writing through the pointer would change the spec for every other definition that builds the same schema, so
// that the first one to build it would hide its anonymous items from the others.
func withItems(items *spec.SchemaOrArray, schema *spec.Schema) *spec.SchemaOrArray {
	replaced := *items
	replaced.Schema = schema

	return &replaced
}

// withAdditional returns a copy of additional with schema, for the same reason as [withItems].
func withAdditional(additional *spec.SchemaOrBool, schema *spec.Schema) *spec.SchemaOrBool {
	replaced := *additional
	replaced.Schema = schema

	return &replaced
}
