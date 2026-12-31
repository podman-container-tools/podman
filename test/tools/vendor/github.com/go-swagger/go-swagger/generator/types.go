// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package generator

import (
	"cmp"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/go-viper/mapstructure/v2"

	"github.com/go-openapi/loads"
	"github.com/go-openapi/spec"
	"github.com/go-openapi/strfmt"
	"github.com/go-openapi/swag/conv"
	"github.com/go-openapi/swag/typeutils"
	"github.com/go-swagger/go-swagger/generator/internal/extensions"
	"github.com/go-swagger/go-swagger/generator/internal/goident"
	"github.com/go-swagger/go-swagger/generator/internal/naming"
	"github.com/go-swagger/go-swagger/generator/internal/pkgnames"
)

const (
	iface    = "any"
	array    = "array"
	file     = "file"
	number   = "number"
	integer  = "integer"
	boolean  = "boolean"
	str      = "string"
	object   = "object"
	binary   = "binary"
	body     = "body"
	formData = "formData"
	b64      = "byte"

	// ioReadCloser is the Go type of a stream: "type": "file", or "format": "binary" at the top of a body or a response.
	ioReadCloser      = "io.ReadCloser"
	typeKindPrimitive = "primitive"
)

type typeResolver struct {
	Doc           *loads.Document
	ModelsPackage string // package alias (e.g. "models")
	ModelsFullPkg string // fully qualified package (e.g. "github.com/example/models")
	ModelName     string
	KnownDefs     map[string]struct{}

	// unexported fields
	keepDefinitionsPkg string
	knownDefsKept      map[string]struct{}
	definitionPkg      string // pkg alias to fill in GenSchema.Pkg
	mangler            naming.Mangler
	pkgMangler         func(string, string) string
	noDefaultOmitEmpty bool
	objectAsMap        bool // render an object without properties as map[string]any (--with-object-as-map)

	// streamBinary resolves "format": "binary" as a stream (io.ReadCloser) instead of strfmt.Binary.
	//
	// Only the builder of a body parameter or a response sets it, on its own copy of the resolver, when the schema is a
	// binary string: a string has no properties or items, so the flag never reaches a nested schema.
	streamBinary bool

	// diagnostics receives the observations of the resolver, see [GenOpts.OnDiagnostic].
	diagnostics *diagnostics
	formats     goFormats
}

func newTypeResolver(pkg string, doc *loads.Document, opts *GenOpts) *typeResolver {
	resolver := typeResolver{
		ModelsPackage:      pkg,
		Doc:                doc,
		KnownDefs:          make(map[string]struct{}, len(doc.Spec().Definitions)),
		mangler:            opts.LanguageOpts.Mangler,
		pkgMangler:         opts.LanguageOpts.ManglePackageName,
		noDefaultOmitEmpty: opts.NoDefaultOmitEmpty,
		objectAsMap:        opts.WantsObjectAsMap,
		diagnostics:        opts.diagnostics,
		formats:            goFormats{registry: opts.formatRegistry()},
	}

	resolver.setDefs()

	return &resolver
}

// NewWithModelName clones a type resolver and specifies a new model name.
func (t *typeResolver) NewWithModelName(name string) *typeResolver {
	tt := &typeResolver{
		ModelsPackage: t.ModelsPackage,
		Doc:           t.Doc,
		KnownDefs:     make(map[string]struct{}, len(t.Doc.Spec().Definitions)),
		mangler:       t.mangler,
		pkgMangler:    t.pkgMangler,
		formats:       t.formats,
	}

	tt.setDefs()
	tt.ModelName = name

	// propagates kept definitions
	tt.keepDefinitionsPkg = t.keepDefinitionsPkg
	tt.knownDefsKept = t.knownDefsKept
	tt.definitionPkg = t.definitionPkg
	tt.noDefaultOmitEmpty = t.noDefaultOmitEmpty
	tt.objectAsMap = t.objectAsMap
	tt.diagnostics = t.diagnostics

	return tt
}

//nolint:gocognit,maintidx // maitainers: refactor
func (t *typeResolver) ResolveSchema(schema *spec.Schema, isAnonymous, isRequired bool) (result resolvedType, err error) {
	defer func() {
	}()

	if schema == nil {
		result.IsInterface = true
		result.GoType = iface
		return result, nil
	}

	defer func() {
		if _, ok := t.isNullableOverride(schema); ok {
			result.IsNullableSet = true
		}
	}()

	extType, isExternalType := t.resolveExternalType(schema.Extensions)
	if isExternalType {
		tpe, pkg, alias := t.knownDefGoType(t.ModelName, *schema, t.goTypeName)
		if extType.Hints.Kind != "" && !extType.Embedded {
			// use hint to qualify type
			result = t.shortCircuitResolveExternal(tpe, pkg, alias, extType, schema, isRequired)
			result.IsExternal = isAnonymous // mark anonymous external types only, not definitions
			return result, nil
		}

		// use spec to qualify type
		defer func() { // enforce bubbling up decisions taken about being an external type
			// mark this type as an embedded external definition if requested
			result.IsEmbedded = extType.Embedded
			result.IsExternal = isAnonymous // for non-embedded, mark anonymous external types only, not definitions

			if extType.Hints.Kind == "" && result.IsBinary {
				// with no hint, an external type for "format": "binary" is a stream (an interface such as io.Reader):
				// it gets no validation. Use hints.kind to say otherwise.
				result.IsBinary = false
				result.IsCustomFormatter = false
				result.IsPrimitive = false
				result.IsStream = true
			}

			result.IsAnonymous = false
			result.IsAliased = true
			result.IsNullable = isRequired
			if extType.Hints.Nullable != nil {
				result.IsNullable = conv.Value(extType.Hints.Nullable)
			}

			result.IsMap = false
			result.AliasedType = result.GoType
			result.IsInterface = false
			result.IsScalar = false

			if result.IsEmbedded {
				result.ElemType = &resolvedType{
					IsExternal:             isAnonymous, // mark anonymous external types only, not definitions
					IsInterface:            false,
					Pkg:                    extType.Import.Package,
					PkgAlias:               extType.Import.Alias,
					SkipExternalValidation: conv.Value(extType.Hints.NoValidation),
				}
				if extType.Import.Alias != "" {
					result.ElemType.GoType = extType.Import.Alias + "." + extType.Type
				} else {
					result.ElemType.GoType = extType.Type
				}
				result.ElemType.setKind(extType.Hints.Kind)
				if result.IsInterface || result.IsStream {
					result.ElemType.IsNullable = false
				}
				if extType.Hints.Nullable != nil {
					result.ElemType.IsNullable = conv.Value(extType.Hints.Nullable)
				}
				// embedded external: by default consider validation is skipped for the external type
				//
				// NOTE: at this moment the template generates a type assertion, so this setting does not really matter
				// for embedded types.
				if extType.Hints.NoValidation != nil {
					result.ElemType.SkipExternalValidation = conv.Value(extType.Hints.NoValidation)
				} else {
					result.ElemType.SkipExternalValidation = true
				}
			} else {
				// non-embedded external type: by default consider that validation is enabled (SkipExternalValidation: false)
				result.SkipExternalValidation = conv.Value(extType.Hints.NoValidation)
			}

			if nullable, ok := t.isNullableOverride(schema); ok {
				result.IsNullable = nullable
			}
		}()
	}

	tpe := t.firstType(schema)
	if len(schema.Type) > 1 {
		t.diagnostics.reportf(SeverityWarning, CodeMultipleTypes, "",
			"a schema with several types %v is not supported: the first type, %q, is used", []string(schema.Type), tpe)
	}
	var returns bool

	if ref := schema.Ref.String(); ref != "" && len(schema.Type) == 0 {
		guardRefValidations(t.diagnostics, ref, tpe, schema)
	} else {
		guardValidations(t.diagnostics, tpe, schema, schema.Type...)
	}

	returns, result, err = t.resolveSchemaRef(schema, isRequired)

	if returns {
		if !isAnonymous {
			result.IsMap = false
			result.IsComplexObject = true
		}

		return result, err
	}

	defer func() {
		result.setExtensions(schema, tpe, t.noDefaultOmitEmpty)
	}()

	// special case of swagger type "file", rendered as io.ReadCloser interface
	if t.firstType(schema) == file {
		result.SwaggerType = file
		result.IsPrimitive = true
		result.IsNullable = false
		result.GoType = ioReadCloser
		result.IsStream = true
		return result, nil
	}

	returns, result = t.resolveFormat(schema, isAnonymous, isRequired)
	if returns {
		return result, err
	}

	result.IsNullable = t.isNullable(schema) || isRequired

	switch tpe {
	case array:
		result, err = t.resolveArray(schema, isAnonymous, false)

	case file, number, integer, boolean:
		result.Extensions = schema.Extensions
		result.GoType = typeMapping[tpe]
		result.SwaggerType = tpe
		result.IsScalar = isScalarGoType(result.GoType)
		t.inferAliasing(&result, schema, isAnonymous, isRequired)

		switch tpe {
		case boolean:
			result.IsPrimitive = true
			result.IsCustomFormatter = false
			result.IsNullable = nullableBool(schema, isRequired)
		case number, integer:
			result.IsPrimitive = true
			result.IsCustomFormatter = false
			result.IsNullable = nullableNumber(schema, isRequired)
		case file:
		}

	case str:
		result.GoType = str
		result.SwaggerType = str
		result.IsScalar = true
		t.inferAliasing(&result, schema, isAnonymous, isRequired)

		result.IsPrimitive = true
		result.IsNullable = nullableString(schema, isRequired)
		result.Extensions = schema.Extensions

	case object:
		result, err = t.resolveObject(schema, isAnonymous)
		if err != nil {
			result = resolvedType{}
			break
		}
		result.HasDiscriminator = schema.Discriminator != ""

	case "null":
		if schema.Validations().HasObjectValidations() {
			// no explicit object type, but inferred from object validations:
			// this makes the type a map[string]any instead of any
			result, err = t.resolveObject(schema, isAnonymous)
			if err != nil {
				result = resolvedType{}
				break
			}
			result.HasDiscriminator = schema.Discriminator != ""
			break
		}

		result.GoType = iface
		result.SwaggerType = object
		result.IsNullable = false
		result.IsInterface = true

	default:
		err = fmt.Errorf("unresolvable: %v (format %q)", schema.Type, schema.Format)
	}

	return result, err
}

func (t *typeResolver) setDefs() {
	for k, sch := range t.Doc.Spec().Definitions {
		tpe, _, _ := t.knownDefGoType(k, sch, nil)
		t.KnownDefs[tpe] = struct{}{}
	}
}

func (t typeResolver) resolveExternalType(ext spec.Extensions) (*externalTypeDefinition, bool) {
	extType, hasExt := hasExternalType(t.diagnostics, ext)
	if !hasExt {
		return nil, false
	}

	if goident.IsBuiltinType(extType.Type) && extType.Import.Package == "" && extType.Import.Alias == "" {
		// a builtin type, e.g. string or []byte: no package, and nothing to validate.
		// Its kind does not follow the spec: a format such as binary must not turn it into a stream.
		if extType.Hints.Kind == "" {
			extType.Hints.Kind = typeKindPrimitive
		}
		if extType.Hints.NoValidation == nil {
			extType.Hints.NoValidation = new(true)
		}

		return extType, true
	}

	if extType.Hints.NoValidation == nil && (extType.isInterfaceKind() || isModelDefaultImport(extType.Import.Package)) {
		// by default, generated code does not call Validate on an interface or a stream, e.g. io.Reader, nor on a type of
		// the packages that models import, e.g. strfmt.DateTime: only runtime.Validatable has this method.
		extType.Hints.NoValidation = new(true)
	}

	// NOTE:
	// * a package that every model imports keeps its name, e.g. strfmt. Any other package is renamed when it takes such a name
	// * if no package is specified, defaults to models (as provided from CLI or defaut generation location for models)
	toAlias := func(pkg string) string {
		mangled := t.pkgMangler(pkg, "")
		if modelDefaultImports()[mangled] == pkg {
			return mangled
		}

		return pkgnames.Deconflict(mangled, func(in string) string {
			return in + "ext"
		})
	}

	switch {
	case extType.Import.Package != "" && extType.Import.Alias == "":
		extType.Import.Alias = toAlias(extType.Import.Package)
	case extType.Import.Package == "" && extType.Import.Alias != "":
		extType.Import.Package = t.ModelsFullPkg
	case extType.Import.Package == "" && extType.Import.Alias == "":
		// in this case, the external type is assumed to be present in the current package.
		// For completion, whenever this type is used in anonymous types declared by operations,
		// we assume this is the package where models are expected to be found.
		extType.Import.Package = t.ModelsFullPkg
		if extType.Import.Package != "" {
			extType.Import.Alias = toAlias(extType.Import.Package)
		}
	}

	return extType, true
}

// knownDefGoType returns go type, package and package alias for definition.
func (t typeResolver) knownDefGoType(def string, schema spec.Schema, clearFunc func(string) string) (string, string, string) {
	ext := schema.Extensions
	nm, hasGoName := ext.GetString(extensions.GoName)

	// x-go-name tells the Go identifier here, verbatim. Ignore a value that is not
	// a plain identifier so it cannot break out and inject unwanted declarations downstream.
	if hasGoName {
		if override, ok := goident.SanitizeNameOverride(nm); !ok {
			t.diagnostics.reportf(SeverityWarning, CodeInvalidExtension, "",
				"%s value %q is not a valid Go identifier: skipped", extensions.GoName, nm)
		} else if override != "" {
			def = override
		}
	}
	extType, isExternalType := t.resolveExternalType(ext)
	if !isExternalType || extType.Embedded {
		if clearFunc == nil {
			return def, t.definitionPkg, ""
		}
		return clearFunc(def), t.definitionPkg, ""
	}

	// external type definition trumps regular type resolution
	if extType.Import.Alias == "" {
		return extType.Type, extType.Import.Package, extType.Import.Alias
	}
	return extType.Import.Alias + "." + extType.Type, extType.Import.Package, extType.Import.Alias
}

// withKeepDefinitionsPackage instructs the type resolver to keep previously resolved package name for
// definitions known at the moment it is first called.
func (t *typeResolver) withKeepDefinitionsPackage(definitionsPackage string) *typeResolver {
	t.keepDefinitionsPkg = definitionsPackage
	t.knownDefsKept = make(map[string]struct{}, len(t.KnownDefs))
	for k := range t.KnownDefs {
		t.knownDefsKept[k] = struct{}{}
	}

	return t
}

// withDefinitionPackage sets the definition pkg that object/struct types to be generated
// in GenSchema.Pkg field.
// ModelsPackage field can not replace definitionPkg since ModelsPackage will be prepend to .GoType,
// while definitionPkg is just used to fill the .Pkg in GenSchema.
func (t *typeResolver) withDefinitionPackage(pkg string) *typeResolver {
	t.definitionPkg = pkg
	return t
}

func (t *typeResolver) resolveSchemaRef(schema *spec.Schema, isRequired bool) (returns bool, result resolvedType, err error) {
	if schema.Ref.String() == "" {
		return false, result, nil
	}

	returns = true
	var ref *spec.Schema
	var er error

	ref, er = spec.ResolveRef(t.Doc.Spec(), &schema.Ref)
	if er != nil {
		err = er
		return returns, result, err
	}

	extType, isExternalType := t.resolveExternalType(schema.Extensions)
	if isExternalType {
		// deal with validations for an aliased external type
		result.SkipExternalValidation = conv.Value(extType.Hints.NoValidation)
	}

	var res resolvedType
	if _, isExternal := t.resolveExternalType(ref.Extensions); ref.Ref.String() != "" && !isExternal {
		// a $ref to a $ref is an alias: it keeps the kind of its target. ResolveSchema would resolve it as a struct.
		_, res, er = t.resolveSchemaRef(ref, isRequired)
	} else {
		res, er = t.ResolveSchema(ref, false, isRequired)
	}
	if er != nil {
		err = er
		return returns, result, err
	}
	result = res
	if ref.Ref.String() != "" && result.aliasedGoType == "" {
		result.aliasedGoType = res.GoType
	}

	externalRef, er := classifyExternalRef(t.Doc.Spec(), ref)
	if er != nil {
		return returns, result, er
	}
	if externalRef == externalRefStruct {
		// the definition is a struct of its own, not an alias
		result.aliasedGoType = ""
		result.IsComplexObject = true
	}

	tn := filepath.Base(schema.Ref.GetURL().Fragment)
	tpe, pkg, alias := t.knownDefGoType(tn, *ref, t.goTypeName)
	if t.streamBinary && result.IsStream {
		// a streamed body or response uses io.ReadCloser, not the definition (generated as strfmt.Binary)
		tpe = ""
	}
	if tpe != "" {
		result.GoType = tpe
		result.Pkg = pkg
		result.PkgAlias = alias
	}
	if result.checksFormat() {
		// an external type such as strfmt.DateTime: validated like a schema with this format, since it has no Validate method
		result.IsAliased = false
	}
	result.HasDiscriminator = res.HasDiscriminator
	result.IsBaseType = result.HasDiscriminator
	result.IsNullable = result.IsNullable || t.isNullable(ref) // this has to be overridden for slices and maps
	if _, ok := t.isNullableOverride(ref); ok {
		result.IsNullableSet = true
	}
	result.IsEnumCI = false

	return returns, result, err
}

func (t *typeResolver) inferAliasing(result *resolvedType, _ *spec.Schema, isAnonymous bool, _ bool) {
	if !isAnonymous && t.ModelName != "" {
		result.AliasedType = result.GoType
		result.IsAliased = true
		result.GoType = t.goTypeName(t.ModelName)
		result.Pkg = t.definitionPkg
	}
}

func (t *typeResolver) resolveFormat(schema *spec.Schema, isAnonymous bool, isRequired bool) (returns bool, result resolvedType) {
	if schema.Format != "" {
		// defaults to string
		result.SwaggerType = str
		if len(schema.Type) > 0 {
			result.SwaggerType = schema.Type[0]
		}

		schFmt := strings.ReplaceAll(schema.Format, "-", "")
		if tpe, goFormat, ok := t.formats.resolve(result.SwaggerType, schema.Format); ok {
			returns = true
			result.GoType = tpe
			result.setFormat(goFormat)
		}

		if tpe, ok := typeMapping[schFmt]; !returns && ok {
			returns = true
			result.GoType = tpe
		}

		result.SwaggerFormat = schema.Format
		result.IsScalar = isScalarGoType(result.GoType) || result.hasScalarFormat()
		t.inferAliasing(&result, schema, isAnonymous, isRequired)
		result.IsPrimitive = true
		if schFmt == binary && t.streamBinary {
			// a binary body or response is a stream: an io.ReadCloser interface, not a primitive type
			result.GoType = ioReadCloser
			result.IsCustomFormatter = false
			result.IsPrimitive = false
			result.IsStream = true
		}
		result.IsBase64 = result.isBase64Format(schFmt)
		result.IsBinary = schFmt == binary && !result.IsStream
		// propagate extensions in resolvedType
		result.Extensions = schema.Extensions

		switch result.SwaggerType {
		case str:
			result.IsNullable = nullableStrfmt(schema, isRequired)
		case number, integer:
			result.IsNullable = nullableNumber(schema, isRequired)
		default:
			result.IsNullable = t.isNullable(schema)
		}
	}

	guardFormatConflicts(t.diagnostics, schema.Format, schema)
	guardNumberFormat(t.diagnostics, result, schema)
	return returns, result
}

// isNullable hints the generator as to render the type with a pointer or not.
//
// A schema is deemed nullable (i.e. rendered by a pointer) when:
// - a custom extension says it has to be so
// - it is an object with properties
// - it is a composed object (allOf)
//
// The interpretation of Required as a mean to make a type nullable is carried out elsewhere.
func (t *typeResolver) isNullable(schema *spec.Schema) bool {
	if nullable, ok := t.isNullableOverride(schema); ok {
		return nullable
	}

	return len(schema.Properties) > 0 || len(schema.AllOf) > 0
}

// isNullableOverride determines a nullable flag forced by an extension.
func (t *typeResolver) isNullableOverride(schema *spec.Schema) (bool, bool) {
	check := func(extension string) (bool, bool) {
		v, found := schema.Extensions[extension]
		nullable, cast := v.(bool)
		return nullable, found && cast
	}

	if nullable, ok := check(extensions.IsNullable); ok {
		return nullable, ok
	}

	if nullable, ok := check(extensions.Nullable); ok {
		return nullable, ok
	}

	return false, false
}

func (t *typeResolver) firstType(schema *spec.Schema) string {
	if len(schema.Type) == 0 || schema.Type[0] == "" {
		return object
	}
	// JSON-Schema multiple types, e.g. {"type": [ "object", "array" ]} are not supported: keep the first one.
	//
	// maintainers: should keep the first _supported_ type, e.g. skip null
	return schema.Type[0]
}

func (t *typeResolver) resolveArray(schema *spec.Schema, isAnonymous, isRequired bool) (result resolvedType, err error) {
	result.IsArray = true
	result.IsNullable = false

	if schema.AdditionalItems != nil {
		result.HasAdditionalItems = (schema.AdditionalItems.Allows || schema.AdditionalItems.Schema != nil)
	}

	if schema.Items == nil {
		result.GoType = "[]" + iface
		result.SwaggerType = array
		result.SwaggerFormat = ""
		t.inferAliasing(&result, schema, isAnonymous, isRequired)

		return result, nil
	}

	if len(schema.Items.Schemas) > 0 {
		result.IsArray = false
		result.IsTuple = true
		result.SwaggerType = array
		result.SwaggerFormat = ""
		t.inferAliasing(&result, schema, isAnonymous, isRequired)

		return result, nil
	}

	// resolve anonymous items
	rt, err := t.ResolveSchema(schema.Items.Schema, true, false)
	if err != nil {
		return result, err
	}

	// Override the general nullability rule from ResolveSchema() in array elements:
	// - only complex items are nullable (when not discriminated, not forced by x-nullable)
	// - arrays of allOf have non nullable elements when not forced by x-nullable
	elem := schema.Items.Schema
	if elem.Ref.String() != "" {
		// drill into $ref to figure out whether we want the element type to nullable or not
		resolved, erf := spec.ResolveRef(t.Doc.Spec(), &elem.Ref)
		if erf != nil {
			return result, erf
		}
		elem = resolved
	}

	nullable, ok := t.isNullableOverride(schema.Items.Schema)
	if !ok {
		nullable, ok = t.isNullableOverride(elem)
	}
	if ok {
		rt.IsNullable = nullable
		rt.IsNullableSet = true
	} else {
		// this differs from isNullable for elements with AllOf
		rt.IsNullable = len(elem.Properties) > 0 && !rt.HasDiscriminator
	}

	result.GoType = "[]" + rt.GoType
	if rt.IsNullable && !strings.HasPrefix(rt.GoType, "*") {
		result.GoType = "[]*" + rt.GoType
	}

	result.ElemType = &rt
	result.SwaggerType = array
	result.SwaggerFormat = ""
	result.IsEnumCI = hasEnumCI(schema.Extensions)
	t.inferAliasing(&result, schema, isAnonymous, isRequired)
	result.Extensions = schema.Extensions

	return result, nil
}

func (t *typeResolver) goTypeName(nm string) string {
	if len(t.knownDefsKept) > 0 {
		// if a definitions package has been defined, already resolved definitions are
		// always resolved against their original package (e.g. "models"), and not the
		// current package.
		// This allows complex anonymous extra schemas to reuse known definitions generated in another package.
		if _, ok := t.knownDefsKept[nm]; ok {
			return strings.Join([]string{t.keepDefinitionsPkg, t.mangler.GoName(nm)}, ".")
		}
	}

	if t.ModelsPackage == "" {
		return t.mangler.GoName(nm)
	}
	if _, ok := t.KnownDefs[nm]; ok {
		return strings.Join([]string{t.ModelsPackage, t.mangler.GoName(nm)}, ".")
	}
	return t.mangler.GoName(nm)
}

//nolint:gocognit // maintainers: refactor
func (t *typeResolver) resolveObject(schema *spec.Schema, isAnonymous bool) (result resolvedType, err error) {
	result.IsAnonymous = isAnonymous

	result.IsBaseType = schema.Discriminator != ""
	if !isAnonymous {
		result.SwaggerType = object
		tpe, pkg, alias := t.knownDefGoType(t.ModelName, *schema, t.goTypeName)
		result.GoType = tpe
		result.Pkg = pkg
		result.PkgAlias = alias
	}
	if len(schema.AllOf) > 0 {
		result.GoType = t.goTypeName(t.ModelName)
		result.IsComplexObject = true
		var isNullable bool
		for _, sch := range schema.AllOf {
			p := sch
			if t.isNullable(&p) {
				isNullable = true
			}
		}
		if override, ok := t.isNullableOverride(schema); ok {
			// prioritize x-nullable extensions
			result.IsNullable = override
		} else {
			result.IsNullable = isNullable
		}
		result.SwaggerType = object
		return result, nil
	}

	// if this schema has properties, build a map of property name to
	// resolved type, this should also flag the object as anonymous,
	// when a ref is found, the anonymous flag will be reset
	if len(schema.Properties) > 0 {
		result.IsNullable = t.isNullable(schema)
		result.IsComplexObject = true
		// no return here, still need to check for additional properties
	}

	// account for additional properties, also when implied
	if addp := impliedAdditionalProperties(schema, t.objectAsMap); addp != nil && addp.Schema != nil {
		sch := addp.Schema
		et, er := t.ResolveSchema(sch, sch.Ref.String() == "", false)
		if er != nil {
			err = er
			return result, err
		}

		result.IsMap = !result.IsComplexObject

		result.SwaggerType = object

		if et.IsExternal {
			// external AdditionalProperties are a special case because we look ahead into schemas
			extType, _, _ := t.knownDefGoType(t.ModelName, *sch, t.goTypeName)
			et.GoType = extType
		}

		// only complex map elements are nullable (when not forced by x-nullable)
		//
		// maintainers: figure out if required to check when not discriminated like arrays?
		et.IsNullable = !et.IsArray && t.isNullable(sch)
		if et.IsNullable {
			result.GoType = "map[string]*" + et.GoType
		} else {
			result.GoType = "map[string]" + et.GoType
		}

		// Resolving nullability conflicts for:
		// - map[][]...[]{items}
		// - map[]{aliased type}
		//
		// when IsMap is true and the type is a distinct definition,
		// aliased type or anonymous construct generated independently.
		//
		// IsMapNullOverride is to be handled by the generator for special cases
		// where the map element is considered non nullable and the element itself is.
		//
		// This allows to appreciate nullability according to the context
		needsOverride := result.IsMap && (et.IsArray || (sch.Ref.String() != "" || et.IsAliased || et.IsAnonymous))

		if needsOverride {
			var er error
			if et.IsArray {
				var it resolvedType
				s := sch
				// resolve the last items after nested arrays
				for s.Items != nil && s.Items.Schema != nil {
					it, er = t.ResolveSchema(s.Items.Schema, sch.Ref.String() == "", false)
					if er != nil {
						return result, er
					}
					s = s.Items.Schema
				}

				// mark an override when nullable status conflicts, i.e. when the original type is not already nullable
				if !it.IsAnonymous || it.IsAnonymous && it.IsNullable {
					result.IsMapNullOverride = true
				}
			} else {
				// this locks the generator on the local nullability status
				result.IsMapNullOverride = true
			}
		}

		t.inferAliasing(&result, schema, isAnonymous, false)
		result.ElemType = &et
		return result, nil
	}

	if len(schema.Properties) > 0 {
		return result, nil
	}

	// an object without property and without AdditionalProperties schema is rendered as any
	result.IsMap = true
	result.SwaggerType = object
	result.IsNullable = false
	// an object without properties but with MinProperties or MaxProperties is rendered as map[string]any
	result.IsInterface = len(schema.Properties) == 0 && !schema.Validations().HasObjectValidations()
	if result.IsInterface {
		result.GoType = iface
	} else {
		result.GoType = "map[string]any"
	}

	return result, err
}

// nullableBool makes a boolean a pointer when we want to distinguish the zero value from no value set.
// This is the case when:
// - a x-nullable extension says so in the spec
// - it is **not** a read-only property
// - it is a required property
// - it has a default value.
func nullableBool(schema *spec.Schema, isRequired bool) bool {
	if nullable := nullableExtension(schema.Extensions); nullable != nil {
		return *nullable
	}
	required := isRequired && schema.Default == nil && !schema.ReadOnly
	optional := !isRequired && (schema.Default != nil || schema.ReadOnly)

	return required || optional
}

// nullableNumber makes a number a pointer when we want to distinguish the zero value from no value set.
// This is the case when:
// - a x-nullable extension says so in the spec
// - it is **not** a read-only property
// - it is a required property
// - boundaries defines the zero value as a valid value:
//   - there is a non-exclusive boundary set at the zero value of the type
//   - the [min,max] range crosses the zero value of the type
func nullableNumber(schema *spec.Schema, isRequired bool) bool {
	if nullable := nullableExtension(schema.Extensions); nullable != nil {
		return *nullable
	}
	hasDefault := schema.Default != nil && !typeutils.IsZero(schema.Default)

	isMin := schema.Minimum != nil && (*schema.Minimum != 0 || schema.ExclusiveMinimum)
	bcMin := schema.Minimum != nil && *schema.Minimum == 0 && !schema.ExclusiveMinimum
	isMax := schema.Minimum == nil && (schema.Maximum != nil && (*schema.Maximum != 0 || schema.ExclusiveMaximum))
	bcMax := schema.Maximum != nil && *schema.Maximum == 0 && !schema.ExclusiveMaximum
	isMinMax := (schema.Minimum != nil && schema.Maximum != nil && *schema.Minimum < *schema.Maximum)
	bcMinMax := (schema.Minimum != nil && schema.Maximum != nil && (*schema.Minimum < 0 && 0 < *schema.Maximum))

	nullable := !schema.ReadOnly && (isRequired || (hasDefault && !isMin && !isMax && !isMinMax) || bcMin || bcMax || bcMinMax)
	return nullable
}

func (t *typeResolver) shortCircuitResolveExternal(tpe, pkg, alias string, extType *externalTypeDefinition, schema *spec.Schema, isRequired bool) resolvedType {
	// short circuit type resolution for external types
	var result resolvedType
	result.Extensions = schema.Extensions
	result.GoType = tpe
	result.Pkg = pkg
	result.PkgAlias = alias
	result.IsInterface = false
	// by default consider that we have a type with validations. Use hint "interface" or "noValidation" to disable validations
	result.SkipExternalValidation = conv.Value(extType.Hints.NoValidation)
	result.IsNullable = isRequired

	result.setKind(extType.Hints.Kind)
	if result.IsInterface || result.IsStream {
		result.IsNullable = false
	}
	if extType.Hints.Nullable != nil {
		result.IsNullable = conv.Value(extType.Hints.Nullable)
	}

	if nullable, ok := t.isNullableOverride(schema); ok {
		result.IsNullable = nullable // x-nullable directive rules them all
	}

	// other extensions
	if result.IsArray {
		result.IsEmptyOmitted = false
		tpe = "array"
	}

	result.setExtensions(schema, tpe, t.noDefaultOmitEmpty)
	return result
}

// nullableString makes a string nullable when we want to distinguish the zero value from no value set.
// This is the case when:
// - a x-nullable extension says so in the spec
// - it is **not** a read-only property
// - it is a required property
// - it has a MinLength property set to 0
// - it has a default other than "" (the zero for strings) and no MinLength or zero MinLength.
func nullableString(schema *spec.Schema, isRequired bool) bool {
	if nullable := nullableExtension(schema.Extensions); nullable != nil {
		return *nullable
	}
	hasDefault := schema.Default != nil && !typeutils.IsZero(schema.Default)

	isMin := schema.MinLength != nil && *schema.MinLength != 0
	bcMin := schema.MinLength != nil && *schema.MinLength == 0

	nullable := !schema.ReadOnly && (isRequired || (hasDefault && !isMin) || bcMin)
	return nullable
}

func nullableStrfmt(schema *spec.Schema, isRequired bool) bool {
	notBinary := schema.Format != binary
	if nullable := nullableExtension(schema.Extensions); nullable != nil && notBinary {
		return *nullable
	}
	hasDefault := schema.Default != nil && !typeutils.IsZero(schema.Default)

	nullable := !schema.ReadOnly && (isRequired || hasDefault)
	return notBinary && nullable
}

func nullableExtension(ext spec.Extensions) *bool {
	if ext == nil {
		return nil
	}

	if boolPtr := boolExtension(ext, extensions.Nullable); boolPtr != nil {
		return boolPtr
	}

	return boolExtension(ext, extensions.IsNullable)
}

func boolExtension(ext spec.Extensions, key string) *bool {
	if v, ok := ext[key]; ok {
		if bb, ok := v.(bool); ok {
			return &bb
		}
	}
	return nil
}

func hasEnumCI(ve spec.Extensions) bool {
	v, ok := ve[extensions.GoEnumCI]
	if !ok {
		return false
	}

	isEnumCI, ok := v.(bool)
	// All enumeration types are case-sensitive by default
	return ok && isEnumCI
}

func warnSkipValidation(diagnostics *diagnostics, types any) func(string, any) {
	return func(validation string, value any) {
		value = reflect.Indirect(reflect.ValueOf(value)).Interface()
		diagnostics.reportf(SeverityWarning, CodeIncompatibleValidation, "",
			"validation %s (value: %v) does not fit type %v: skipped", validation, value, types)
	}
}

// validatedSchema is a schema or simple schema with validations.
type validatedSchema interface {
	Validations() spec.SchemaValidations
	SetValidations(validations spec.SchemaValidations)
}

// guardValidations removes (with a warning) validations that don't fit with the schema type.
//
// Notice that the "enum" validation is allowed on any type but file.
func guardValidations(diagnostics *diagnostics, tpe string, schema validatedSchema, types ...string) {
	if len(types) == 0 {
		types = []string{tpe}
	}

	guardValidationsWith(warnSkipValidation(diagnostics, types), tpe, schema)
}

// guardRefValidations removes (with a warning) the validations next to a $ref that don't fit the type of a schema
// without type. The type of the $ref target is not known here.
func guardRefValidations(diagnostics *diagnostics, ref, tpe string, schema validatedSchema) {
	guardValidationsWith(func(validation string, value any) {
		value = reflect.Indirect(reflect.ValueOf(value)).Interface()
		diagnostics.reportf(SeverityWarning, CodeIncompatibleValidation, "",
			"validation %s (value: %v) next to $ref %q is not supported: skipped", validation, value, ref)
	}, tpe, schema)
}

func guardValidationsWith(warn func(string, any), tpe string, schema validatedSchema) {
	v := schema.Validations()
	defer func() {
		schema.SetValidations(v)
	}()

	if tpe != array {
		v.ClearArrayValidations(warn)
	}

	if tpe != str && tpe != file {
		v.ClearStringValidations(warn)
	}

	if tpe != object {
		v.ClearObjectValidations(warn)
	}

	if tpe != number && tpe != integer {
		v.ClearNumberValidations(warn)
	}

	if tpe == file {
		// keep MinLength/MaxLength on file
		if v.Pattern != "" {
			warn("pattern", v.Pattern)
			v.Pattern = ""
		}
		if v.HasEnum() {
			warn("enum", v.Enum)
			v.Enum = nil
		}
	}

	// other cases:  mapped as any: no validations allowed but Enum
}

// guardFormatConflicts handles all conflicting properties
// (for schema model or simple schema) when a format is set.
//
// At this moment, validation guards already handle all known conflicts, but for the
// special case of binary: string validations count runes, not bytes, and an enum of octets is not supported.
func guardFormatConflicts(diagnostics *diagnostics, format string, schema interface {
	Validations() spec.SchemaValidations
	SetValidations(validations spec.SchemaValidations)
},
) {
	v := schema.Validations()
	msg := fmt.Sprintf("for format %q", format)

	// for this format, no additional validations are supported
	if format == "binary" {
		// no string validations on binary values (strfmt.Binary or a stream)
		v.ClearStringValidations(warnSkipValidation(diagnostics, msg))
		if v.HasEnum() {
			warnSkipValidation(diagnostics, msg)("enum", v.Enum)
			v.Enum = nil
		}
		schema.SetValidations(v)
	}
	// more cases should be inserted here if they arise
}

// resolvedType is a swagger type that has been resolved and analyzed for usage
// in a template.
type resolvedType struct {
	IsAnonymous       bool
	IsArray           bool
	IsMap             bool
	IsInterface       bool
	IsPrimitive       bool
	IsCustomFormatter bool
	IsAliased         bool
	IsNullable        bool
	// IsNullableSet reports whether nullability was explicitly set by an extension.
	IsNullableSet  bool
	IsStream       bool
	IsEmptyOmitted bool
	IsJSONString   bool
	IsEnumCI       bool
	IsBase64       bool
	// IsBinary marks "format": "binary" resolved as strfmt.Binary: like IsBase64, it gets no format validation.
	IsBinary   bool
	IsExternal bool
	// IsScalar marks a Go type with a string, boolean or numeric underlying type: it satisfies validate.Scalar.
	// An external type (x-go-type) is never a scalar, since its underlying type is unknown.
	IsScalar bool
	// isEnumType marks the enum of a parameter, a header or their items with a defined type (--with-enum-types):
	// GoType is the defined type, and AliasedType the Go type of the values that binders parse and formatters take.
	isEnumType bool

	// A tuple gets rendered as an anonymous struct with P{index} as property name
	IsTuple            bool
	HasAdditionalItems bool

	// A complex object gets rendered as a struct
	IsComplexObject bool

	// A polymorphic type
	IsBaseType       bool
	HasDiscriminator bool

	GoType        string
	Pkg           string
	PkgAlias      string
	AliasedType   string
	SwaggerType   string
	SwaggerFormat string
	Extensions    spec.Extensions

	// aliasedGoType is the Go type of the definition at the end of a chain of $ref, when GoType is an alias of it.
	aliasedGoType string

	// The type of the element in a slice or map
	ElemType *resolvedType

	// IsMapNullOverride indicates that a nullable object is used within an
	// aliased map. In this case, the reference is not rendered with a pointer
	IsMapNullOverride bool

	// IsSuperAlias indicates that the aliased type is really the same type,
	// e.g. in golang, this translates to: type A = B
	IsSuperAlias bool

	// IsEmbedded applies to externally defined types. When embedded, a type
	// is generated in models that embeds the external type, with the Validate
	// method.
	IsEmbedded bool

	SkipExternalValidation bool

	// goFormat describes the Go type of the swagger format. It is nil for a builtin Go type.
	goFormat *strfmt.GoFormat
}

// IsStrfmt tells if the Go type of the format comes from the strfmt package. These types have the JSON methods.
func (rt resolvedType) IsStrfmt() bool {
	return rt.goFormat != nil && rt.goFormat.PkgPath == strfmtPkgPath
}

// IsStringFormat tells if the Go type of the format has string as its underlying type, like strfmt.UUID: a string
// literal converts to it.
//
// Other formats, such as strfmt.Date or strfmt.Duration, read their text with UnmarshalText.
func (rt resolvedType) IsStringFormat() bool {
	return rt.goFormat != nil && rt.goFormat.Underlying == strfmt.UnderlyingString
}

// RegistryFormat returns the name of the format in the registry of the generated code. It differs from SwaggerFormat when the
// spec uses an alias from the configuration file.
func (rt resolvedType) RegistryFormat() string {
	if rt.goFormat != nil {
		return rt.goFormat.Format
	}

	return rt.SwaggerFormat
}

// ComparesEnumValues tells if the enum of a parameter compares Go values, decoded from the spec.
//
// The text of a value may differ from the one in the spec: the duration "1m" is written "1m0s".
func (rt resolvedType) ComparesEnumValues() bool {
	return rt.IsNumberFormat() || rt.IsCustomFormatter && !rt.IsStringFormat() && !rt.IsEnumCI
}

func simpleResolvedType(diagnostics *diagnostics, formats goFormats, tn, fmt string, items *spec.Items, v *spec.CommonValidations) (result resolvedType) {
	result.SwaggerType = tn
	result.SwaggerFormat = fmt

	defer func() {
		guardValidations(diagnostics, result.SwaggerType, v)
	}()

	if tn == file {
		// special case of swagger type "file", rendered as io.ReadCloser interface
		result.IsPrimitive = true
		result.GoType = ioReadCloser
		result.IsStream = true
		return result
	}

	if fmt != "" {
		defer func() {
			guardFormatConflicts(diagnostics, result.SwaggerFormat, v)
			guardNumberFormat(diagnostics, result, v)
		}()

		if tpe, goFormat, ok := formats.resolve(tn, fmt); ok {
			result.GoType = tpe
			result.IsPrimitive = true
			result.setFormat(goFormat)
			result.IsScalar = isScalarGoType(tpe) || result.hasScalarFormat()
			// special case of swagger format "byte", rendered as a strfmt.Base64 type: no validation
			result.IsBase64 = result.isBase64Format(fmt)
			result.IsBinary = fmt == binary
			return result
		}
	}

	if tpe, ok := typeMapping[tn]; ok {
		result.GoType = tpe
		_, result.IsPrimitive = primitives[tpe]
		result.IsPrimitive = ok
		result.IsScalar = isScalarGoType(tpe)
		return result
	}

	if tn == array {
		result.IsArray = true
		result.IsPrimitive = false
		result.IsCustomFormatter = false
		result.IsNullable = false
		if items == nil {
			result.GoType = "[]" + iface
			return result
		}
		res := simpleResolvedType(diagnostics, formats, items.Type, items.Format, items.Items, &items.CommonValidations)
		result.GoType = "[]" + res.GoType
		result.ElemType = &res
		return result
	}
	result.GoType = tn
	_, result.IsPrimitive = primitives[tn]
	return result
}

// Zero returns an initializer for the type.
func (rt resolvedType) Zero() string {
	// if type is aliased, provide zero from the aliased type
	if rt.IsAliased {
		if zr, ok := rt.zeroOf(rt.AliasedType); ok {
			return rt.GoType + "(" + zr + ")"
		}
	}
	// zero value of a builtin type, or described by the format registry
	if zr, ok := rt.zeroOf(rt.GoType); ok {
		return zr
	}
	// map and slice initializer
	if rt.IsMap {
		return "make(" + rt.GoType + ", 50)"
	} else if rt.IsArray {
		return "make(" + rt.GoType + ", 0, 50)"
	}
	// object initializer
	if rt.IsTuple || rt.IsComplexObject {
		if rt.IsNullable {
			return "new(" + rt.GoType + ")"
		}
		return rt.GoType + "{}"
	}
	// interface initializer
	if rt.IsInterface {
		return "nil"
	}

	return ""
}

// IsEnumType tells if the value is an enum with a defined type, declared with a parameter or a header.
func (rt resolvedType) IsEnumType() bool {
	return rt.isEnumType
}

// BaseGoType returns the Go type that binders parse a value into, and that formatters take: the type of the values
// of an enum type, or else GoType.
func (rt resolvedType) BaseGoType() string {
	if rt.isEnumType {
		return rt.AliasedType
	}

	return rt.GoType
}

// Typed returns value, of type BaseGoType, converted to GoType.
func (rt resolvedType) Typed(value string) string {
	if rt.isEnumType {
		return rt.GoType + "(" + value + ")"
	}

	return value
}

// TypedRef returns a pointer to value, of type BaseGoType, converted to a pointer to GoType.
func (rt resolvedType) TypedRef(value string) string {
	if rt.isEnumType {
		return "(*" + rt.GoType + ")(&" + value + ")"
	}

	return "&" + value
}

// TypedPtr returns pointer, a pointer to a value of type BaseGoType, converted to a pointer to GoType.
func (rt resolvedType) TypedPtr(pointer string) string {
	if rt.isEnumType {
		return "(*" + rt.GoType + ")(" + pointer + ")"
	}

	return pointer
}

// Untyped returns value, of type GoType, converted to BaseGoType.
func (rt resolvedType) Untyped(value string) string {
	if rt.isEnumType {
		return rt.AliasedType + "(" + value + ")"
	}

	return value
}

// UntypedValue returns the value of expr converted to BaseGoType, like [resolvedType.Untyped], and dereferences expr
// when it is a pointer to an enum type.
func (rt resolvedType) UntypedValue(expr string) string {
	if rt.isEnumType && rt.IsNullable && !rt.IsArray {
		return rt.AliasedType + "(*" + expr + ")"
	}

	return rt.Untyped(expr)
}

// ToString returns a string conversion for a type akin to a string.
func (rt resolvedType) ToString(value string) string {
	if !rt.IsPrimitive || (rt.SwaggerType != str && !rt.IsNumberFormat()) || rt.IsStream {
		return ""
	}
	if rt.IsCustomFormatter {
		if rt.IsAliased && (rt.isEnumType || !rt.IsNumberFormat()) { // the definition of a number format has a String method
			return fmt.Sprintf("%s(%s).String()", rt.AliasedType, value)
		}
		return value + ".String()"
	}
	var deref string
	if rt.IsNullable {
		deref = "*"
	}
	if rt.GoType == str || rt.GoType == "*"+str {
		return fmt.Sprintf("%s%s", deref, value)
	}

	return fmt.Sprintf("string(%s%s)", deref, value)
}

// isBase64Format tells if the format is "byte", or an alias of it. It is false if the configuration file replaces the Go type.
func (rt resolvedType) isBase64Format(format string) bool {
	if rt.goFormat != nil {
		return rt.IsStrfmt() && rt.goFormat.Format == b64
	}

	return format == b64
}

// setFormat keeps the description of a format. Generated code parses its values with the format registry, and writes
// them with String.
func (rt *resolvedType) setFormat(goFormat *strfmt.GoFormat) {
	rt.goFormat = goFormat
	rt.IsCustomFormatter = goFormat != nil
}

// isFormatType tells if goType is the Go type that the registry describes for the format, e.g. "strfmt.DateTime".
//
// It is false for a type generated from this format, such as a definition or an enum.
func (rt resolvedType) isFormatType(goType string) bool {
	return rt.goFormat != nil && qualifiedGoType(*rt.goFormat) == goType
}

// IsFormatType tells if this type is the Go type that the registry describes for its format, e.g. "strfmt.DateTime",
// or an alias of it.
//
// This type has no Validate(strfmt.Registry) method: templates check its value with validate.FormatOf.
func (rt resolvedType) IsFormatType() bool {
	return rt.isFormatType(cmp.Or(rt.aliasedGoType, rt.GoType))
}

// checksFormat tells if the value of this type is checked with validate.FormatOf: the noValidation hint skips this check.
func (rt resolvedType) checksFormat() bool {
	return rt.IsFormatType() && !rt.SkipExternalValidation
}

// hasScalarFormat tells if the Go type of the format has a string, boolean or numeric underlying type.
func (rt resolvedType) hasScalarFormat() bool {
	return rt.goFormat != nil && rt.goFormat.IsScalar()
}

// zeroOf returns the zero value of goType, if it is a builtin type or the Go type of the format.
func (rt resolvedType) zeroOf(goType string) (string, bool) {
	if rt.isFormatType(goType) {
		return rt.goFormat.PkgName + "." + rt.goFormat.Zero, true
	}

	zr, ok := zeroes[goType]

	return zr, ok
}

func (rt *resolvedType) setExtensions(schema *spec.Schema, origType string, noDefaultOmitEmpty bool) {
	rt.IsEnumCI = hasEnumCI(schema.Extensions)
	rt.setIsEmptyOmitted(schema, origType, noDefaultOmitEmpty)
	rt.setIsJSONString(schema, origType)

	if customTag, found := schema.Extensions[extensions.GoCustomTag]; found {
		if rt.Extensions == nil {
			rt.Extensions = make(spec.Extensions)
		}
		rt.Extensions[extensions.GoCustomTag] = customTag
	}
}

func (rt *resolvedType) setIsEmptyOmitted(schema *spec.Schema, tpe string, noDefaultOmitEmpty bool) {
	if v, found := schema.Extensions[extensions.OmitEmpty]; found {
		omitted, cast := v.(bool)
		rt.IsEmptyOmitted = omitted && cast
		return
	}
	if noDefaultOmitEmpty {
		// --no-default-omit-empty: do not add omitempty unless explicitly requested
		// with x-omitempty (handled above) - required properties never get omitempty
		// regardless, that is enforced separately where struct tags are rendered.
		rt.IsEmptyOmitted = false
		return
	}
	// array of primitives are by default not empty-omitted, but arrays of aliased type are
	rt.IsEmptyOmitted = (tpe != array) || rt.IsAliased
}

func (rt *resolvedType) setIsJSONString(schema *spec.Schema, _ string) {
	_, found := schema.Extensions[extensions.GoJSONString]
	if !found {
		rt.IsJSONString = false
		return
	}
	rt.IsJSONString = true
}

func (rt *resolvedType) setKind(kind string) {
	switch kind {
	case "map":
		rt.IsMap = true
		rt.IsArray = false
		rt.IsComplexObject = false
		rt.IsInterface = false
		rt.IsStream = false
		rt.IsTuple = false
		rt.IsPrimitive = false
		rt.SwaggerType = object
	case "array":
		rt.IsMap = false
		rt.IsArray = true
		rt.IsComplexObject = false
		rt.IsInterface = false
		rt.IsStream = false
		rt.IsTuple = false
		rt.IsPrimitive = false
		rt.SwaggerType = array
	case "object":
		rt.IsMap = false
		rt.IsArray = false
		rt.IsComplexObject = true
		rt.IsInterface = false
		rt.IsStream = false
		rt.IsTuple = false
		rt.IsPrimitive = false
		rt.SwaggerType = object
	case "interface", "null":
		rt.IsMap = false
		rt.IsArray = false
		rt.IsComplexObject = false
		rt.IsInterface = true
		rt.IsStream = false
		rt.IsTuple = false
		rt.IsPrimitive = false
		rt.SwaggerType = iface
	case "stream":
		rt.IsMap = false
		rt.IsArray = false
		rt.IsComplexObject = false
		rt.IsInterface = false
		rt.IsStream = true
		rt.IsTuple = false
		rt.IsPrimitive = false
		rt.SwaggerType = file
	case "tuple":
		rt.IsMap = false
		rt.IsArray = false
		rt.IsComplexObject = false
		rt.IsInterface = false
		rt.IsStream = false
		rt.IsTuple = true
		rt.IsPrimitive = false
		rt.SwaggerType = array
	case typeKindPrimitive:
		rt.IsMap = false
		rt.IsArray = false
		rt.IsComplexObject = false
		rt.IsInterface = false
		rt.IsStream = false
		rt.IsTuple = false
		rt.IsPrimitive = true
	default: // empty, or unknown: hasExternalType reports an unknown kind
	}
}

// x-go-type:
//
//	 type: mytype
//	 import:
//	   package:
//	   alias:
//	 hints:
//	   kind: map|object|array|interface|primitive|stream|tuple
//	   nullable: true|false
//	embedded: true
type externalTypeDefinition struct {
	Type   string
	Import struct {
		Package string
		Alias   string
	}
	Hints struct {
		Kind         string
		Nullable     *bool
		NoValidation *bool
	}
	Embedded bool
}

// isInterfaceKind tells if the kind hint describes a Go interface, for which nil is the zero value.
func (d *externalTypeDefinition) isInterfaceKind() bool {
	switch d.Hints.Kind {
	case "interface", "null", "stream":
		return true
	default:
		return false
	}
}

func hasExternalType(diagnostics *diagnostics, ext spec.Extensions) (*externalTypeDefinition, bool) {
	v, ok := ext[extensions.GoType]
	if !ok {
		return nil, false
	}

	var extType externalTypeDefinition
	err := mapstructure.Decode(v, &extType)
	if err != nil {
		diagnostics.reportf(SeverityWarning, CodeInvalidExtension, "", "%s extension %v cannot be decoded: skipped", extensions.GoType, v)
		return nil, false
	}

	// Input sanitization: type and (explicit) import alias are emitted verbatim into
	// generated source as a type reference and an import-block alias.
	//
	// A value that is not a plain Go identifier could break out of those positions and
	// inject declarations. Skip a malformed extension (consistent with the
	// decode-error handling above) so the spec falls back to normal generation.
	//
	// The import package is rendered as a %q string literal and is left as-is —
	// its capability (importing an arbitrary package) is documented, not a
	// syntactic injection.
	if extType.Type != "" && !goident.IsQualifiedType(extType.Type) && !goident.IsBuiltinType(extType.Type) {
		diagnostics.reportf(SeverityWarning, CodeInvalidExtension, "",
			"%s type %q is not a valid Go type name: skipped", extensions.GoType, extType.Type)
		return nil, false
	}
	if extType.Import.Alias != "" && !goident.IsIdentifier(extType.Import.Alias) {
		diagnostics.reportf(SeverityWarning, CodeInvalidExtension, "",
			"%s import alias %q is not a valid Go identifier: skipped", extensions.GoType, extType.Import.Alias)
		return nil, false
	}
	if _, known := externalTypeKinds[extType.Hints.Kind]; !known {
		diagnostics.reportf(SeverityWarning, CodeInvalidExtension, "",
			"%s hint kind %q is not supported: ignored", extensions.GoType, extType.Hints.Kind)
	}

	return &extType, true
}

// externalTypeKinds are the values of the kind hint of x-go-type that [resolvedType.setKind] supports.
var externalTypeKinds = map[string]struct{}{ //nolint:gochecknoglobals // read-only lookup table
	"": {}, "map": {}, "object": {}, "array": {}, "interface": {}, "null": {}, typeKindPrimitive: {}, "stream": {}, "tuple": {},
}
