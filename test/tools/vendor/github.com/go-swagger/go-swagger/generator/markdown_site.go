// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package generator

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/go-openapi/spec"

	"github.com/go-swagger/go-swagger/generator/internal/extensions"
	"github.com/go-swagger/go-swagger/generator/internal/funcmaps"
)

// GenerateMarkdownSite builds a folder of markdown pages from a swagger specification: one page per operation and per
// model, with an index page in each folder. Hugo can build the result, with any theme.
//
// Set opts with [ForMarkdownSite]. The pages go to [GenOpts.Target].
func GenerateMarkdownSite(modelNames, operationIDs []string, opts *GenOpts) error {
	if opts != nil && !opts.IsMarkdownSite {
		return errors.New("options to generate a markdown site should be set with ForMarkdownSite")
	}

	generator, err := newAppGenerator("", modelNames, operationIDs, opts)
	if err != nil {
		return err
	}

	return opts.summarize(generator.generateMarkdownSite())
}

func (a *appGenerator) generateMarkdownSite() error {
	app, err := a.makeCodegenApp()
	if err != nil {
		return err
	}

	if a.DumpData {
		return dumpData(os.Stdout, app)
	}

	return newRenderer(a.GenOpts).renderSite(&app)
}

// GenPage is the data of a page template of generate markdown site.
//
// App is always set. Group, Operation and Model are set for the sections operation_groups, operations and models.
type GenPage struct {
	// Name is the name of the section entry for an application page. Otherwise it is the name of the group, the
	// operation or the model.
	Name string

	// Weight is the rank of the page among the groups, the operations of its group, or the models. It starts at 1.
	Weight int

	// Package is the folder of the operations of a tag, empty for models.
	Package string

	// Tags and UseTags are those of the operation. Without UseTags, its page goes in no tag folder.
	Tags    []string
	UseTags bool

	// Tag is the tag of a group page. It has only a name when the spec does not describe the tag.
	Tag *spec.Tag

	App       *GenApp
	Group     *GenOperationGroup
	Operation *GenOperation
	Model     *GenDefinition
}

// PageTarget locates an operation, a model, a tag or an application page in the pages of generate markdown site. See pageRef.
type PageTarget struct {
	Name   string // Name is the name in the spec
	Path   string // Path goes from the folder of the current page to the target page, or is empty on the same page
	Anchor string // Anchor is the id of a heading, or is empty for the top of the page
}

// Ref returns the path of the target followed by its anchor, such as "../models/pet.md#model-petowner".
//
// It escapes the path: a layout may put blanks or parentheses in file names, which would end a markdown link.
func (t PageTarget) Ref() string {
	ref := (&url.URL{Path: t.Path}).String()
	if t.Anchor == "" {
		return ref
	}

	return ref + "#" + t.Anchor
}

// sitePage is a page to write.
type sitePage struct {
	template  *TemplateOpts
	data      *GenPage
	dir, name string
}

func (p *sitePage) path() string {
	return filepath.Join(p.dir, p.name)
}

// siteTarget is an entry of the site index: page is the page that holds the target.
type siteTarget struct {
	page   *sitePage
	name   string
	anchor string
}

// site is the plan of generate markdown site. Every path is known before the first page is rendered, so that a page may
// link to any other.
type site struct {
	pages   []*sitePage
	taken   map[string]string         // URL of each page → its path
	targets map[[2]string]*siteTarget // kind and name → where it is
	current *sitePage                 // the page being rendered
}

// Kinds of targets for pageRef.
const (
	operationTarget = "operation"
	modelTarget     = "model"
	tagTarget       = "tag"
	pageTarget      = "page" // an application page
)

// renderSite plans the pages, then writes them one after the other: pageRef depends on the current page.
func (g *renderer) renderSite(app *GenApp) error {
	plan, err := g.planSite(app)
	if err != nil {
		return err
	}

	g.site = plan
	for _, page := range plan.pages {
		plan.current = page
		if err := g.writeTo(page.template, page.data, page.dir, page.name); err != nil {
			return err
		}
	}

	return nil
}

func (g *renderer) planSite(app *GenApp) (*site, error) {
	s := &site{
		taken:   make(map[string]string),
		targets: make(map[[2]string]*siteTarget),
	}

	// index pages come first: an operation or a model never takes their place
	for i := range g.Sections.Application {
		entry := &g.Sections.Application[i]
		page, err := s.add(g, entry, &GenPage{Name: entry.Name, App: app}, false)
		if err != nil {
			return nil, err
		}

		s.index(page, pageTarget, entry.Name, entry.Name, "")
	}

	weight := 0
	for i := range app.OperationGroups {
		group := &app.OperationGroups[i]
		if !group.Operations[0].UseTags {
			continue // these operations are in no tag folder
		}

		weight++
		g.diagnostics.rendered(&g.diagnostics.packages)
		data := &GenPage{
			Name:    group.Name,
			Weight:  weight,
			Package: group.Operations[0].Package,
			UseTags: true,
			Tag:     g.tagOf(app, group),
			App:     app,
			Group:   group,
		}
		page, err := s.addAll(g, g.Sections.OperationGroups, data, false)
		if err != nil {
			return nil, err
		}

		s.index(page, tagTarget, group.Name, data.Tag.Name, "")
	}

	for i := range app.OperationGroups {
		group := &app.OperationGroups[i]
		for j := range group.Operations {
			op := &group.Operations[j]
			g.diagnostics.rendered(&g.diagnostics.operations)
			page, err := s.addAll(g, g.Sections.Operations, &GenPage{
				Name:      op.Name,
				Weight:    j + 1,
				Package:   op.Package,
				Tags:      op.Tags,
				UseTags:   op.UseTags,
				App:       app,
				Group:     group,
				Operation: op,
			}, true)
			if err != nil {
				return nil, err
			}

			s.index(page, operationTarget, op.Name, op.Name, "")
			s.indexInlined(page, op.ExtraSchemas)
		}
	}

	for i := range app.Models {
		model := &app.Models[i]
		g.diagnostics.rendered(&g.diagnostics.models)
		page, err := s.addAll(g, g.Sections.Models, &GenPage{
			Name:   model.Name,
			Weight: i + 1,
			App:    app,
			Model:  model,
		}, true)
		if err != nil {
			return nil, err
		}

		s.index(page, modelTarget, model.GoName, model.Name, "")
		s.indexInlined(page, model.ExtraSchemas)
	}

	return s, nil
}

// addAll adds a page for each entry of a section. It returns the first one: links go there.
func (s *site) addAll(g *renderer, section []TemplateOpts, data *GenPage, rename bool) (*sitePage, error) {
	var first *sitePage
	for i := range section {
		page, err := s.add(g, &section[i], data, rename)
		if err != nil {
			return nil, err
		}
		if first == nil {
			first = page
		}
	}

	return first, nil
}

// add plans a page. When its URL is taken, rename adds a suffix to the file name; otherwise add returns an error.
func (s *site) add(g *renderer, entry *TemplateOpts, data *GenPage, rename bool) (*sitePage, error) {
	dir, name, err := g.location(entry, data)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve the path of the page %s %q: %w", entry.Name, data.Name, err)
	}

	page := &sitePage{template: entry, data: data, dir: dir, name: name}
	if rename {
		ext := filepath.Ext(name)
		stem := strings.TrimSuffix(name, ext)
		if stem == "" { // no letter or digit in the name
			stem = entry.Name
			page.name = stem + ext
		}

		// Hugo reads index.md as a page without children: it would drop the rest of the folder
		for i := 2; strings.EqualFold(page.name, "index.md") || s.taken[pageURL(page.path())] != ""; i++ {
			page.name = stem + "-" + strconv.Itoa(i) + ext
		}
	}

	key := pageURL(page.path())
	if other := s.taken[key]; other != "" {
		return nil, fmt.Errorf("the pages %q and %q have the same URL: change the layout", other, page.path())
	}

	s.taken[key] = page.path()
	s.pages = append(s.pages, page)

	return page, nil
}

// pageURL returns a key that is the same for two files that Hugo serves at one URL, or that a case-insensitive file
// system does not tell apart: pet.md, PET.md and pet/_index.md.
func pageURL(pth string) string {
	key := strings.ToLower(filepath.ToSlash(pth))
	if path.Ext(key) != ".md" {
		return key
	}

	key = strings.TrimSuffix(key, ".md")
	if base := path.Base(key); base == "_index" || base == "index" {
		return path.Dir(key)
	}

	return key
}

func (s *site) index(page *sitePage, kind, key, name, anchor string) {
	if page == nil { // the layout has no page for this kind
		return
	}

	id := [2]string{kind, key}
	if _, found := s.targets[id]; found {
		return
	}

	s.targets[id] = &siteTarget{page: page, name: name, anchor: anchor}
}

func (s *site) indexInlined(page *sitePage, schemas GenSchemaList) {
	for _, schema := range schemas {
		if schema.Name == "" {
			continue
		}

		name := schemaTypeName(schema)
		s.index(page, modelTarget, name, schema.Name, funcmaps.Slugify("Model: "+name))
	}
}

// schemaTypeName returns the Go name of the type of an inlined model.
func schemaTypeName(schema GenSchema) string {
	if schema.GoName != "" {
		return schema.GoName
	}

	return schema.GoType[strings.LastIndex(schema.GoType, ".")+1:]
}

// tagOf finds the tag of an operation group, which only knows its Go package.
func (g *renderer) tagOf(app *GenApp, group *GenOperationGroup) *spec.Tag {
	pkg := group.Operations[0].Package
	matches := func(name string) bool {
		return name != "" && g.LanguageOpts.ManglePackageName(name, "") == pkg
	}

	for i := range app.Tags {
		tag := &app.Tags[i]
		goName, _ := tag.Extensions.GetString(extensions.GoName)
		operationTag, _ := tag.Extensions.GetString(extensions.GoOperationTag)
		if matches(tag.Name) || matches(goName) || matches(operationTag) {
			return tag
		}
	}

	for _, op := range group.Operations {
		for _, name := range op.Tags {
			if matches(name) {
				return &spec.Tag{TagProps: spec.TagProps{Name: name}}
			}
		}
	}

	return &spec.Tag{TagProps: spec.TagProps{Name: pkg}}
}

// pageRef locates an operation, a model, a tag or an application page from the current page. It returns nil when there is
// no such page: --model or --operation left it out, its type is external, or the layout has no page for it.
//
// A model is found by its Go type name, an operation by its name, a tag by the name of its operation group, and an
// application page by the name of its entry in the layout.
func (g *GenOpts) pageRef(kind, name string) (*PageTarget, error) {
	switch kind {
	case operationTarget, modelTarget, tagTarget, pageTarget:
	default:
		return nil, fmt.Errorf("unknown page target %q: use %q, %q, %q or %q",
			kind, operationTarget, modelTarget, tagTarget, pageTarget)
	}
	if g.site == nil {
		return nil, errors.New("pageRef works only with generate markdown site")
	}

	target, found := g.site.targets[[2]string{kind, strings.TrimPrefix(name, "*")}]
	if !found {
		return nil, nil //nolint:nilnil // a template tests the result: {{ with pageRef ... }}
	}

	ref := &PageTarget{Name: target.name, Anchor: target.anchor}
	if target.page == g.site.current && target.anchor != "" {
		return ref, nil
	}

	rel, err := filepath.Rel(g.site.current.dir, target.page.path())
	if err != nil {
		return nil, err
	}
	ref.Path = filepath.ToSlash(rel)

	return ref, nil
}

var (
	// shortcodes matches a Hugo shortcode: {{< name >}} or {{% name %}}, without another opening inside.
	shortcodes = regexp.MustCompile(`\{\{<(?:[^{]|\{[^{])*?>\}\}|\{\{%(?:[^{]|\{[^{])*?%\}\}`)

	shortcodeOpenings = strings.NewReplacer("{{<", "&#123;{<", "{{%", "&#123;{%")
	lineBreaks        = strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ")
	unescapedPipes    = regexp.MustCompile(`(^|[^\\])\|`)
)

// hugoText escapes the Hugo shortcodes of a text taken from the spec, so that Hugo prints them.
//
// Hugo prints {{</* name */>}} as {{< name >}}, in a paragraph and in a code block. An opening without its closing has no
// such form: hugoText turns its first brace into an HTML entity.
//
// It drops the blanks at the end: a YAML block ends with a line break.
func hugoText(in string) string {
	in = strings.TrimRightFunc(in, unicode.IsSpace)
	if !strings.Contains(in, "{{<") && !strings.Contains(in, "{{%") {
		return in
	}

	var out strings.Builder
	last := 0
	for _, match := range shortcodes.FindAllStringIndex(in, -1) {
		const delimiter = 3 // the length of {{< and of >}}
		out.WriteString(shortcodeOpenings.Replace(in[last:match[0]]))

		code := in[match[0]:match[1]]
		inner := code[delimiter : len(code)-delimiter]
		if strings.Contains(inner, "/*") || strings.Contains(inner, "*/") {
			out.WriteString(shortcodeOpenings.Replace(code))
		} else {
			out.WriteString(code[:delimiter] + "/*" + inner + "*/" + code[len(code)-delimiter:])
		}
		last = match[1]
	}
	out.WriteString(shortcodeOpenings.Replace(in[last:]))

	return out.String()
}

// hugoCell prepares a text taken from the spec for the cell of a table: on one line, without HTML, with its pipes
// and shortcodes escaped.
func hugoCell(in string) string {
	text := hugoText(lineBreaks.Replace(strings.TrimSpace(in)))

	return unescapedPipes.ReplaceAllString(text, `$1\|`)
}
