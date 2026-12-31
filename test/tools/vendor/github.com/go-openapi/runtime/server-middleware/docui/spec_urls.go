// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package docui

import (
	"fmt"
	"slices"
)

// NamedSpecURL locates a spec document, and gives the name displayed for it in the selector of the UI.
type NamedSpecURL struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

// WithSpecURLs makes the UI display several spec documents, with a selector to switch from one to another.
//
// The page opens the first document, or the one named in the query parameter urls.primaryName.
// All UIs support this parameter, so a link to a document remains valid with another UI.
//
// [SwaggerUI] has a native selector, in its top bar. [Redoc] and [RapiDoc] have none:
// their default template adds a bar with a selector at the top of the page, and an inline script.
//
// An empty name defaults to the URL. When several documents have the same name, the next ones get a number,
// such as "Pets (2)".
//
// This option takes precedence over [WithSpecURL]. With a single document, it is equivalent to [WithSpecURL].
// Without any document, it does nothing.
//
// A template set by [WithUITemplate] may use the fields .SpecURLs, which is empty for a single document,
// and .SpecURL, the URL of the first document.
func WithSpecURLs(specs ...NamedSpecURL) Option {
	specs = slices.Clone(specs)

	return func(o *options) {
		o.SpecURLs = specs
	}
}

// resolveSpecURLs sets SpecURL to the first of the SpecURLs, and gives each of them a unique name.
//
// It drops the list when there is only one document, so that the page has no selector.
func (o *options) resolveSpecURLs() {
	if len(o.SpecURLs) == 0 {
		return
	}

	o.SpecURL = o.SpecURLs[0].URL
	if len(o.SpecURLs) == 1 {
		o.SpecURLs = nil

		return
	}

	o.SpecURLs = uniqueNames(o.SpecURLs)
}

// uniqueNames returns the specs with unique names, because the selectors use the name as an identifier.
//
// A document keeps its name if no document before it has the same.
func uniqueNames(specs []NamedSpecURL) []NamedSpecURL {
	unique := slices.Clone(specs)
	reserved := make(map[string]struct{}, len(specs))
	for i, spec := range unique {
		if spec.Name == "" {
			unique[i].Name = spec.URL
		}
		reserved[unique[i].Name] = struct{}{}
	}

	seen := make(map[string]struct{}, len(specs))
	for i, spec := range unique {
		name := spec.Name
		if _, duplicate := seen[name]; duplicate {
			// a numbered name must not take the name of another document
			for n := 2; ; n++ {
				name = fmt.Sprintf("%s (%d)", spec.Name, n)
				if _, taken := reserved[name]; !taken {
					break
				}
			}
			reserved[name] = struct{}{}
		}
		seen[name] = struct{}{}
		unique[i].Name = name
	}

	return unique
}

// specSelectorTemplates defines the parts of the selector shared by the templates of Redoc and RapiDoc.
//
// The script sets the attribute spec-url of the UI element. It must run before the UI reads this attribute:
// place it after the element, and before any classic script that loads the UI. Module scripts always run later.
//
// Selecting a document reloads the page, without the fragment, which locates an operation of the previous document.
const specSelectorTemplates = `{{ define "specSelectorStyle" }}
    <style>
      :root {
        --docui-bar-height: 44px;
      }

      #docui-bar {
        position: sticky;
        top: 0;
        z-index: 1000;
        box-sizing: border-box;
        height: var(--docui-bar-height);
        display: flex;
        align-items: center;
        gap: 0.5em;
        padding: 0 1em;
        background: #1b1b1b;
        color: #fff;
        font: 14px sans-serif;
      }

      #docui-spec {
        min-width: 0;
      }
    </style>
{{- end }}
{{- define "specSelector" }}
    <div id="docui-bar">
      <label for="docui-spec">Select a definition</label>
      <select id="docui-spec">
        {{- range .SpecURLs }}
        <option value="{{ .Name }}" data-url="{{ .URL }}">{{ .Name }}</option>
        {{- end }}
      </select>
    </div>
{{- end }}
{{- define "specSelectorScript" }}
    <script>
      (function() {
        const select = document.getElementById('docui-spec');
        const query = new URLSearchParams(window.location.search);
        const options = Array.from(select.options);
        const selected = options.find((option) => option.value === query.get('urls.primaryName')) || options[0];

        selected.selected = true;
        document.querySelector('redoc, rapi-doc').setAttribute('spec-url', selected.dataset.url);

        select.addEventListener('change', () => {
          query.set('urls.primaryName', select.value);
          window.location.assign(window.location.pathname + '?' + query);
        });
      })();
    </script>
{{- end }}`
