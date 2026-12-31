// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package generator

import (
	"cmp"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/go-openapi/spec"

	"github.com/go-swagger/go-swagger/generator/internal/extensions"
	"github.com/go-swagger/go-swagger/generator/internal/goident"
)

// polyRole is the part a definition plays in a polymorphic hierarchy.
type polyRole uint8

const (
	// rolePlain marks a definition outside any hierarchy.
	rolePlain polyRole = iota
	// roleRoot marks a definition with a discriminator and no parent.
	roleRoot
	// roleLeaf marks a definition with a parent and no children.
	roleLeaf
	// roleIntermediate marks a definition with a parent and children.
	roleIntermediate
)

func (r polyRole) String() string {
	switch r {
	case roleRoot:
		return "root"
	case roleLeaf:
		return "leaf"
	case roleIntermediate:
		return "intermediate"
	default:
		return "plain"
	}
}

// MarshalText prints the role by name in the data dump.
func (r polyRole) MarshalText() ([]byte, error) {
	return []byte(r.String()), nil
}

// IsPolymorphic tells if a value of this role is decoded by a factory into an interface.
func (r polyRole) IsPolymorphic() bool {
	return r == roleRoot || r == roleIntermediate
}

// polyHierarchy is a tree of definitions under one root. The root declares the discriminator property of the tree.
// An intermediate type may declare another one for its subtree: its descendants then carry both.
type polyHierarchy struct {
	Root               string
	DiscriminatorField string // the discriminator of the root
	Members            map[string]*polyMember
}

// polyMember is a definition in a [polyHierarchy].
type polyMember struct {
	Name               string // definition name
	GoType             string
	DiscriminatorValue string
	// DiscriminatorField is the discriminator that selects the member: its own when it declares one, else that of
	// its parent. The factory of a root or an intermediate type switches on it.
	DiscriminatorField string
	// DiscriminatorFields are all the discriminators of the member, root first: each holds DiscriminatorValue.
	DiscriminatorFields []string
	Role                polyRole
	Parent              string   // empty for the root
	Ancestors           []string // root first, without the member
	Children            []string // direct children, sorted
	Descendants         []string // all children at any depth, sorted

	Hierarchy *polyHierarchy `json:"-"`
}

// GenPolyCase is a case of the factory of a root or an intermediate type.
type GenPolyCase struct {
	// Values are the discriminator values of the case.
	Values []string
	// GoType is the struct the case decodes into: the unexported impl struct for the type's own value, or a leaf.
	GoType string
	// Factory is set when the case is an intermediate child: the unexported function that decodes its whole subtree.
	Factory string
}

// polyKind tells what a schema holds: a plain value, a polymorphic value, or a container of polymorphic values.
type polyKind uint8

const (
	// kindPlain marks any use that needs no polymorphic handling, including a $ref to a leaf.
	kindPlain polyKind = iota
	// kindPolymorphicValue marks a $ref to a root or an intermediate: an interface, decoded by a factory.
	kindPolymorphicValue
	// kindContainer marks an array or a map whose elements, at any depth, are polymorphic values.
	kindContainer
)

func (k polyKind) String() string {
	switch k {
	case kindPolymorphicValue:
		return "polymorphic-value"
	case kindContainer:
		return "container"
	default:
		return "plain"
	}
}

// MarshalText prints the kind by name in the data dump.
func (k polyKind) MarshalText() ([]byte, error) {
	return []byte(k.String()), nil
}

// polyOrigin tells how a schema relates to its owner in a hierarchy. It does not depend on the [polyKind]: an
// inherited property may hold a polymorphic value.
type polyOrigin uint8

const (
	// originOwn marks a schema the owner declares itself.
	originOwn polyOrigin = iota
	// originInheritedMember marks the allOf member of a subtype that refers to its parent.
	originInheritedMember
	// originComposedMember marks an allOf member that refers to a member of a hierarchy without inheriting from it:
	// the target declares no discriminator, e.g. a definition composed of a leaf.
	originComposedMember
	// originInherited marks a property, additional properties or additional items of an inherited member: a private
	// field behind an accessor.
	originInherited
	// originDiscriminator marks the discriminator property of a hierarchy: no field, the accessor returns a constant.
	originDiscriminator
)

func (o polyOrigin) String() string {
	switch o {
	case originInheritedMember:
		return "inherited-member"
	case originComposedMember:
		return "composed-member"
	case originInherited:
		return "inherited"
	case originDiscriminator:
		return "discriminator"
	default:
		return "own"
	}
}

// MarshalText prints the origin by name in the data dump.
func (o polyOrigin) MarshalText() ([]byte, error) {
	return []byte(o.String()), nil
}

// IsInheritedMember tells if a schema is the allOf member of a subtype that refers to its parent.
func (o polyOrigin) IsInheritedMember() bool {
	return o == originInheritedMember
}

// HoldsPolymorphic tells if a value of this kind needs a factory to decode.
func (k polyKind) HoldsPolymorphic() bool {
	return k == kindPolymorphicValue || k == kindContainer
}

// IsPolymorphicValue tells if the schema refers to a root or an intermediate.
func (k polyKind) IsPolymorphicValue() bool {
	return k == kindPolymorphicValue
}

// IsContainer tells if the schema is an array or a map of polymorphic values, at any depth.
func (k polyKind) IsContainer() bool {
	return k == kindContainer
}

// GenOwner describes the Go type that a schema belongs to: the type that declares a property, an element, an allOf
// member. A definition owns itself. An inline struct owns its properties.
type GenOwner struct {
	// Name is the definition name, empty for an inline struct.
	Name string
	// GoType is the Go name of the type, empty for an inline struct.
	GoType       string
	ReceiverName string
	IsAnonymous  bool
	IsTuple      bool
	Role         polyRole
	// Hierarchy holds the members of the owner's hierarchy, nil outside any.
	Hierarchy *polyHierarchy `json:"-"`
}

// polyAnalysis holds the hierarchies of a spec, keyed by definition name.
type polyAnalysis struct {
	Members     map[string]*polyMember
	Hierarchies map[string]*polyHierarchy

	excluded map[string]bool // definitions left out, reported once
}

// Role returns the role of the definition name, [rolePlain] when it belongs to no hierarchy.
func (p *polyAnalysis) Role(name string) polyRole {
	if p == nil {
		return rolePlain
	}
	m, ok := p.Members[name]
	if !ok {
		return rolePlain
	}

	return m.Role
}

// RoleOfRef returns the role of the definition that ref points to.
func (p *polyAnalysis) RoleOfRef(ref spec.Ref) polyRole {
	name, ok := localDefinitionName(ref)
	if !ok {
		return rolePlain
	}

	return p.Role(name)
}

// addHoisted registers name, a type hoisted from an inline schema with a discriminator, as a root without children:
// no $ref can point to it from the spec.
//
// The name of a hoisted type is already a Go name.
func (p *polyAnalysis) addHoisted(name string, sch spec.Schema) {
	if p == nil || sch.Discriminator == "" {
		return
	}
	if _, known := p.Members[name]; known {
		return
	}
	h := &polyHierarchy{Root: name, DiscriminatorField: sch.Discriminator, Members: make(map[string]*polyMember)}
	m := &polyMember{
		Name: name, GoType: name, DiscriminatorValue: discriminatorValueOf(name, sch), Role: roleRoot, Hierarchy: h,
		DiscriminatorField: sch.Discriminator, DiscriminatorFields: []string{sch.Discriminator},
	}
	h.Members[name] = m
	p.Members[name] = m
	p.Hierarchies[name] = h
}

// polymorphismOf builds the hierarchies of the definitions of sp.
//
// A definition is a root when it declares a discriminator and has no parent. A definition is a child of the
// definition that one of its allOf members refers to, when that definition declares a discriminator. An intermediate
// repeats the discriminator of its parent, or declares another one for its subtree.
//
// The analysis reports the shapes it cannot place, and leaves the definition out of the hierarchy: two parents, a
// cycle.
func polymorphismOf(sp *spec.Swagger, opts *GenOpts) *polyAnalysis {
	result := &polyAnalysis{
		Members:     make(map[string]*polyMember),
		Hierarchies: make(map[string]*polyHierarchy),
		excluded:    make(map[string]bool),
	}
	if sp == nil || len(sp.Definitions) == 0 {
		return result
	}

	names := make([]string, 0, len(sp.Definitions))
	for name := range sp.Definitions {
		names = append(names, name)
	}
	slices.Sort(names)

	parents := polyParents(sp, names, opts)

	for _, name := range names {
		if _, done := result.Members[name]; done {
			continue
		}
		result.place(sp, name, parents, opts, nil)
	}

	for _, h := range result.Hierarchies {
		h.link()
	}

	return result
}

// inheritDiscriminators makes an intermediate type of each subtype that another definition extends: it sets the
// discriminator that the subtype inherits from its parent, as if the spec repeated it. It returns true when it
// changed the spec.
//
// Swagger 2.0 allows as a discriminator value "the name of this schema or any schema that inherits it": a subtype of
// a subtype inherits from the root too. Without its own discriminator, the middle type would be a struct, and the
// root could not reach the types below it.
//
// Run it once, on the flattened spec, before analysis and before the definitions are copied (specs.GatherModels).
func inheritDiscriminators(sp *spec.Swagger, opts *GenOpts) bool {
	if sp == nil || len(sp.Definitions) == 0 {
		return false
	}

	names := slices.Sorted(maps.Keys(sp.Definitions))
	extended := make(map[string]bool, len(names))
	for _, name := range names {
		for _, member := range sp.Definitions[name].AllOf {
			if target, ok := localDefinitionName(member.Ref); ok && target != name {
				extended[target] = true
			}
		}
	}

	var changed bool
	for progress := true; progress; { // repeat: a deeper subtype inherits once its parent has the discriminator
		progress = false
		for _, name := range names {
			sch := sp.Definitions[name]
			if sch.Discriminator != "" || !extended[name] {
				continue
			}
			parent, field := polyParentOf(sp, &sch)
			if field == "" {
				continue
			}

			sch.Discriminator = field
			sp.Definitions[name] = sch
			progress, changed = true, true
			opts.diagnostics.reportf(SeverityInfo, CodePolymorphism, pointerTo("definitions", name),
				"%q extends %q and is extended in turn: it is an intermediate type, with the discriminator %q it inherits",
				name, parent, field)
		}
	}

	return changed
}

// polyParentOf returns the only allOf $ref member of sch whose definition declares a discriminator, and that
// discriminator. It returns empty strings when there is none, or more than one ([polyParents] warns about these).
func polyParentOf(sp *spec.Swagger, sch *spec.Schema) (parent, field string) {
	for _, member := range sch.AllOf {
		target, ok := localDefinitionName(member.Ref)
		if !ok {
			continue
		}
		if t, known := sp.Definitions[target]; known && t.Discriminator != "" {
			if parent != "" {
				return "", ""
			}
			parent, field = target, t.Discriminator
		}
	}

	return parent, field
}

// polyParents returns the parent of each definition: the target of its allOf $ref member that declares a
// discriminator.
//
// A $ref to a definition without a discriminator composes that definition, even when it belongs to a hierarchy:
// it does not inherit from it.
func polyParents(sp *spec.Swagger, names []string, opts *GenOpts) map[string]string {
	parents := make(map[string]string, len(names))
	for _, name := range names {
		sch := sp.Definitions[name]
		var candidates []string
		for _, member := range sch.AllOf {
			target, ok := localDefinitionName(member.Ref)
			if !ok {
				continue
			}
			if t, known := sp.Definitions[target]; known && t.Discriminator != "" {
				candidates = append(candidates, target)
			}
		}
		switch len(candidates) {
		case 0:
		case 1:
			parents[name] = candidates[0]
		default:
			opts.diagnostics.reportf(SeverityWarning, CodePolymorphism, pointerTo("definitions", name, "allOf"),
				"%q has %d polymorphic parents (%s): only one is supported, %q is left out of the hierarchies and "+
					"holds a value of each",
				name, len(candidates), strings.Join(candidates, ", "), name)
			parents[name] = "" // marked: excluded
		}
	}

	return parents
}

// place adds the definition name to its hierarchy, after its ancestors, and returns its member, or nil when name is
// outside any hierarchy.
func (p *polyAnalysis) place(sp *spec.Swagger, name string, parents map[string]string, opts *GenOpts, path []string) *polyMember {
	if m, done := p.Members[name]; done {
		return m
	}
	if p.excluded[name] {
		return nil
	}
	if i := slices.Index(path, name); i >= 0 {
		cycle := path[i:]
		opts.diagnostics.reportf(SeverityWarning, CodePolymorphism, pointerTo("definitions", name, "allOf"),
			"%q is its own ancestor (%s): %s left out of the hierarchies",
			name, strings.Join(append(slices.Clone(cycle), name), " -> "), strings.Join(cycle, ", "))
		for _, n := range cycle {
			p.excluded[n] = true
		}

		return nil
	}

	sch := sp.Definitions[name]
	parent, hasParent := parents[name]
	if hasParent && parent == "" {
		return nil // excluded: several parents
	}

	if !hasParent {
		if sch.Discriminator == "" {
			return nil
		}
		h := &polyHierarchy{
			Root:               name,
			DiscriminatorField: sch.Discriminator,
			Members:            make(map[string]*polyMember),
		}
		m := newPolyMember(name, sch, roleRoot, h, opts)
		m.DiscriminatorField = sch.Discriminator
		m.DiscriminatorFields = []string{sch.Discriminator}
		h.Members[name] = m
		p.Members[name] = m
		p.Hierarchies[name] = h

		return m
	}

	pm := p.place(sp, parent, parents, opts, append(slices.Clone(path), name))
	if pm == nil {
		p.excluded[name] = true

		return nil
	}
	h := pm.Hierarchy
	m := newPolyMember(name, sch, roleLeaf, h, opts)
	m.DiscriminatorField = cmp.Or(sch.Discriminator, pm.DiscriminatorField)
	m.DiscriminatorFields = slices.Clone(pm.DiscriminatorFields)
	if !slices.Contains(m.DiscriminatorFields, m.DiscriminatorField) {
		// a field of its own: the descendants of the member carry it, besides those of its ancestors
		m.DiscriminatorFields = append(m.DiscriminatorFields, m.DiscriminatorField)
		opts.diagnostics.reportf(SeverityInfo, CodePolymorphism, pointerTo("definitions", name, "discriminator"),
			"%q declares the discriminator %q for its subtree, below %q of %q: its descendants carry %s",
			name, m.DiscriminatorField, pm.DiscriminatorField, parent, strings.Join(m.DiscriminatorFields, ", "))
	}
	m.Parent = parent
	m.Ancestors = append(slices.Clone(pm.Ancestors), parent)
	h.Members[name] = m
	p.Members[name] = m

	return m
}

func newPolyMember(name string, sch spec.Schema, role polyRole, h *polyHierarchy, opts *GenOpts) *polyMember {
	return &polyMember{
		Name:               name,
		GoType:             discriminatorGoTypeOf(name, sch, opts),
		DiscriminatorValue: discriminatorValueOf(name, sch),
		Role:               role,
		Hierarchy:          h,
	}
}

// String prints the hierarchy, one member per line, for tests and debugging.
func (h *polyHierarchy) String() string {
	names := make([]string, 0, len(h.Members))
	for name := range h.Members {
		names = append(names, name)
	}
	slices.Sort(names)

	var b strings.Builder
	b.WriteString(h.Root + " [" + h.DiscriminatorField + "]\n")
	for _, name := range names {
		m := h.Members[name]
		b.WriteString("  " + name + ": " + m.Role.String() + " value=" + strconv.Quote(m.DiscriminatorValue))
		if len(m.DiscriminatorFields) > 1 {
			b.WriteString(" fields=" + strings.Join(m.DiscriminatorFields, ","))
		}
		if m.Parent != "" {
			b.WriteString(" ancestors=" + strings.Join(m.Ancestors, ","))
		}
		if len(m.Descendants) > 0 {
			b.WriteString(" descendants=" + strings.Join(m.Descendants, ","))
		}
		b.WriteByte('\n')
	}

	return b.String()
}

// link fills the children and descendants of the members, and sets the role of members with children.
func (h *polyHierarchy) link() {
	for _, m := range h.Members {
		if m.Parent == "" {
			continue
		}
		parent := h.Members[m.Parent]
		parent.Children = append(parent.Children, m.Name)
		for _, ancestor := range m.Ancestors {
			a := h.Members[ancestor]
			a.Descendants = append(a.Descendants, m.Name)
		}
	}
	for _, m := range h.Members {
		slices.Sort(m.Children)
		slices.Sort(m.Descendants)
		if m.Role == roleLeaf && len(m.Children) > 0 {
			m.Role = roleIntermediate
		}
	}
}

// discriminatorValueOf returns the value of the discriminator property that selects the definition name.
func discriminatorValueOf(name string, sch spec.Schema) string {
	if v, _ := sch.Extensions.GetString(extensions.DiscriminatorValue); v != "" {
		return v
	}
	if v, _ := sch.Extensions.GetString(extensions.Class); v != "" {
		return v
	}

	return name
}

// discriminatorGoTypeOf returns the Go name of the definition name: its x-go-name, or the mangled name.
func discriminatorGoTypeOf(name string, sch spec.Schema, opts *GenOpts) string {
	tpe, _ := sch.Extensions.GetString(extensions.GoName)
	tpe, _ = goident.SanitizeNameOverride(tpe) // the type resolver reports an invalid x-go-name
	if tpe != "" {
		return tpe
	}

	return opts.LanguageOpts.Mangler.GoName(name)
}

// localDefinitionName returns the name of the definition that ref points to, when ref is #/definitions/{name}.
func localDefinitionName(ref spec.Ref) (string, bool) {
	s := ref.String()
	const prefix = "#/definitions/"
	if !strings.HasPrefix(s, prefix) {
		return "", false
	}
	name := strings.TrimPrefix(s, prefix)
	if name == "" || strings.Contains(name, "/") {
		return "", false
	}

	return unescapePointerToken(name), true
}

// unescapePointerToken decodes ~1 and ~0 in a JSON pointer token.
func unescapePointerToken(token string) string {
	if !strings.Contains(token, "~") {
		return token
	}

	return strings.NewReplacer("~1", "/", "~0", "~").Replace(token)
}

// childrenOwner returns the owner of the schemas that sg builds: sg itself when it builds a named type or an inline
// struct, else the owner of sg.
func (sg *schemaGenContext) childrenOwner() GenOwner {
	switch {
	case sg.Named:
		owner := GenOwner{
			Name:         sg.Name,
			GoType:       sg.GenSchema.GoName,
			ReceiverName: sg.Receiver,
			IsTuple:      isTupleSchema(&sg.Schema),
			Role:         sg.polymorphism.Role(sg.Name),
		}
		if m := sg.polymorphismMember(sg.Name); m != nil {
			owner.Hierarchy = m.Hierarchy
		}

		return owner
	case sg.isComposition || sg.Schema.Ref.String() != "":
		return sg.owner
	case len(sg.Schema.Properties) > 0 || len(sg.Schema.AllOf) > 0 || isTupleSchema(&sg.Schema):
		return GenOwner{
			ReceiverName: sg.Receiver,
			IsAnonymous:  true,
			IsTuple:      isTupleSchema(&sg.Schema),
		}
	default:
		return sg.owner
	}
}

// setOwnerAndKind records the owner, the kind and the origin of the schema that sg built. outer is the owner of sg.
func (sg *schemaGenContext) setOwnerAndKind(outer GenOwner) {
	gs := &sg.GenSchema
	if sg.Named {
		gs.Owner = sg.owner
	} else {
		gs.Owner = outer
	}

	switch {
	case sg.Schema.Ref.String() != "" && sg.polymorphism.RoleOfRef(sg.Schema.Ref).IsPolymorphic():
		gs.PolyKind = kindPolymorphicValue
	case gs.IsArray && gs.Items != nil && gs.Items.PolyKind.HoldsPolymorphic():
		gs.PolyKind = kindContainer
	case gs.IsMap && gs.AdditionalProperties != nil && gs.AdditionalProperties.PolyKind.HoldsPolymorphic():
		gs.PolyKind = kindContainer
	default:
		gs.PolyKind = kindPlain
	}

	if sg.Named {
		gs.PolyRole = sg.owner.Role
	}
	if gs.PolyKind == kindPolymorphicValue {
		gs.PolyFactory = polyFactoryName(gs.GoType)
	}

	switch {
	case sg.Named:
		gs.PolyOrigin = originOwn
	case sg.isComposition && sg.Schema.Ref.String() != "" && sg.polymorphism.RoleOfRef(sg.Schema.Ref) != rolePlain:
		gs.PolyOrigin = originComposedMember // a subtype replaces the member of its parent: see [markInheritedMember]
	case sg.IsProperty && !sg.IsElem && outer.discriminates(cmp.Or(sg.specName, sg.Name)):
		gs.PolyOrigin = originDiscriminator
	default:
		gs.PolyOrigin = originOwn
	}
}

// polyCases returns the cases of the factory of member, a root or an intermediate type with impl as its impl struct.
// An intermediate child gets one case for its whole subtree, which its own factory decodes.
func polyCases(member *polyMember, impl string) []GenPolyCase {
	cases := []GenPolyCase{{Values: []string{member.DiscriminatorValue}, GoType: impl}}
	for _, name := range member.Children {
		child := member.Hierarchy.Members[name]
		if child.Role != roleIntermediate {
			cases = append(cases, GenPolyCase{Values: []string{child.DiscriminatorValue}, GoType: child.GoType})

			continue
		}

		values := []string{child.DiscriminatorValue}
		for _, descendant := range child.Descendants {
			values = append(values, member.Hierarchy.Members[descendant].DiscriminatorValue)
		}
		cases = append(cases, GenPolyCase{Values: values, GoType: child.GoType, Factory: "unmarshal" + child.GoType})
	}
	slices.SortFunc(cases, func(a, b GenPolyCase) int { return strings.Compare(a.Values[0], b.Values[0]) })

	return cases
}

// polyStructs returns the structs of the values of member, a root or an intermediate type with impl as its impl struct:
// impl, and the struct of each descendant. The struct of an intermediate descendant is unexported, named by camel.
func polyStructs(member *polyMember, impl string, camel func(string) string) []string {
	structs := make([]string, 0, len(member.Descendants)+1)
	structs = append(structs, impl)
	for _, name := range member.Descendants {
		descendant := member.Hierarchy.Members[name]
		if descendant.Role.IsPolymorphic() {
			structs = append(structs, camel(descendant.GoType))

			continue
		}
		structs = append(structs, descendant.GoType)
	}

	return structs
}

// chainPropertiesOf returns the properties of gs, a root or an intermediate type, along its ancestor chain: those of
// its inherited member first, then those of its other allOf members, then its own. A name appears once.
func chainPropertiesOf(gs *GenSchema) GenSchemaList {
	var props GenSchemaList
	seen := make(map[string]struct{})
	add := func(list GenSchemaList) {
		for _, p := range list {
			if _, ok := seen[p.Name]; ok {
				continue
			}
			seen[p.Name] = struct{}{}
			props = append(props, p)
		}
	}

	for _, member := range gs.AllOf {
		if member.PolyOrigin == originInheritedMember {
			add(member.Properties)
		}
	}
	for i := range gs.AllOf {
		if member := &gs.AllOf[i]; !embedsInInterface(member) {
			add(member.Properties)
		}
	}
	add(gs.Properties)

	return props
}

// embedsInInterface tells if member, an allOf member of a root or an intermediate type, is embedded in its interface:
// the parent, or another polymorphic type. Any other member passes on its properties, like an anonymous member.
func embedsInInterface(member *GenSchema) bool {
	return member.PolyOrigin == originInheritedMember || member.PolyKind == kindPolymorphicValue
}

// discriminates tells if the property name is a discriminator of the owner o.
func (o GenOwner) discriminates(name string) bool {
	if o.Hierarchy == nil {
		return false
	}
	if m, ok := o.Hierarchy.Members[o.Name]; ok {
		return slices.Contains(m.DiscriminatorFields, name)
	}

	return name == o.Hierarchy.DiscriminatorField
}

func (sg *schemaGenContext) polymorphismMember(name string) *polyMember {
	if sg.polymorphism == nil {
		return nil
	}

	return sg.polymorphism.Members[name]
}

// polymorphismMemberOfRef returns the member of a hierarchy that ref points to, nil when there is none.
func (sg *schemaGenContext) polymorphismMemberOfRef(ref spec.Ref) *polyMember {
	name, ok := localDefinitionName(ref)
	if !ok {
		return nil
	}

	return sg.polymorphismMember(name)
}

func isTupleSchema(sch *spec.Schema) bool {
	return sch.Items != nil && len(sch.Items.Schemas) > 0
}

// markInheritedMember sets the origins of the allOf member gs of a subtype, when it refers to the parent of member.
// owner is the subtype.
//
// The member keeps the properties of the parent only: the properties of the parent's own allOf members are not
// marked, the templates do not render them either (three-level hierarchies).
func markInheritedMember(gs *GenSchema, owner GenOwner, member *polyMember, ref spec.Ref) {
	if member == nil {
		return
	}
	if name, ok := localDefinitionName(ref); !ok || name != member.Parent {
		return
	}

	gs.PolyOrigin = originInheritedMember
	gs.Owner = owner
	for j := range gs.Properties {
		if slices.Contains(member.DiscriminatorFields, gs.Properties[j].Name) {
			gs.Properties[j].PolyOrigin = originDiscriminator

			continue
		}
		gs.Properties[j].PolyOrigin = originInherited
	}
	if gs.AdditionalProperties != nil {
		gs.AdditionalProperties.PolyOrigin = originInherited
	}
	if gs.AdditionalItems != nil {
		gs.AdditionalItems.PolyOrigin = originInherited
	}
}

// polyFactoryName returns the name of the function that decodes a value of goType, a polymorphic type: UnmarshalPet
// for Pet, models.UnmarshalPet for models.Pet.
func polyFactoryName(goType string) string {
	if i := strings.LastIndexByte(goType, '.'); i >= 0 {
		return goType[:i+1] + "Unmarshal" + goType[i+1:]
	}

	return "Unmarshal" + goType
}

// composesPolymorphicProperty tells if an inline member of the allOf of sch has a property that holds polymorphic
// values.
func (sg *schemaGenContext) composesPolymorphicProperty(sch *spec.Schema) bool {
	for i := range sch.AllOf {
		member := &sch.AllOf[i]
		if member.Ref.String() == "" && (sg.holdsPolymorphicProperty(member) || sg.composesPolymorphicProperty(member)) {
			return true
		}
	}

	return false
}

// holdsPolymorphicProperty tells if a property of sch holds polymorphic values: a $ref to a root or an intermediate
// type, or an array or a map of them at any depth.
func (sg *schemaGenContext) holdsPolymorphicProperty(sch *spec.Schema) bool {
	for _, prop := range sch.Properties {
		if sg.holdsPolymorphic(&prop) {
			return true
		}
	}

	return false
}

func (sg *schemaGenContext) holdsPolymorphic(sch *spec.Schema) bool {
	switch {
	case sch.Ref.String() != "":
		return sg.polymorphism.RoleOfRef(sch.Ref).IsPolymorphic()
	case sch.Items != nil && sch.Items.Schema != nil:
		return sg.holdsPolymorphic(sch.Items.Schema)
	case sch.AdditionalProperties != nil && sch.AdditionalProperties.Schema != nil:
		return sg.holdsPolymorphic(sch.AdditionalProperties.Schema)
	default:
		return false
	}
}
