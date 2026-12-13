# yaml sub-parser — maintainer notes

This document is the long-form companion to the `yaml` sub-parser
code. The source files keep godoc concise; complex invariants, design
trade-offs, and intentionally-deferred follow-ups live here.

`internal/parsers/yaml/` is a thin wrapper around `github.com/go-openapi/go-yaml`
that consumes the `RawYAML` bodies isolated by
`internal/parsers/grammar/` between `---` fences, plus the
typed-extensions service the grammar lexer calls for `extensions:`
raw blocks.

---

## Table of contents

- [§importers](#importers) — who calls in and the grammar carve-out
- [§typed-extensions](#typed-extensions) — `TypedExtensions` contract
  and the YAML → JSON normalisation rationale
- [§unmarshal-body](#unmarshal-body) — godoc → YAML → JSON pipeline
  for operation / meta bodies
- [§decode](#decode) — the decode options every body runs with
- [§dedent](#dedent) — leading-indent normalisation, first-line vs
  common-prefix strategies, recognised whitespace tokens
- [§sibling-sub-parsers](#sibling-sub-parsers) — the
  `internal/parsers/<name>/` seam this subpackage establishes
- [§quirks-open](#quirks-open) — deferred follow-ups

---

## <a id="importers"></a>§importers — who calls in

Two importer surfaces:

- **The builder layer** — bridge taggers that decide when to parse a
  given `RawYAML` body (the `operations` bridge for
  `swagger:operation` YAML, the `meta` bridge for
  `securityDefinitions`, `infoExtensions`, and `extensions` raw
  blocks).
- **`internal/parsers/grammar/`** — calls `TypedExtensions` from its
  extensions raw-block lexer so `Extension.Value` ships typed.

The grammar import is the one carve-out from the "grammar stays
YAML-free" architecture rule. Every other parser-layer module owes
zero dependencies on a YAML decoder; the carve-out is scoped to the
`extensions:` raw block because the alternative is shipping
stringly-typed extension values to every consumer and re-parsing
downstream.

## <a id="typed-extensions"></a>§typed-extensions — `TypedExtensions` contract

`TypedExtensions(body)` parses the body of an `extensions:` raw block
and returns its top-level entries as JSON-typed values
(`bool` / `float64` / `string` / `[]any` / `map[string]any`).

Two shapes are supported uniformly:

- **Flat scalar form** —
  ```
  extensions:
    x-tag: foo
    x-priority: 5
  ```
- **Nested / typed YAML form** —
  ```
  extensions:
    x-config:
      enabled: true
      threshold: 0.5
      tags: [a, b, c]
  ```

### Why YAML → JSON normalisation

Downstream consumers (vendor-extension targets, code generators, the
spec types' `AddExtension` surface) all expect `map[string]any` with
JSON leaf types. The decode reads every mapping key as text
(`codec.UseStringKeys`), so it already yields `map[string]any`, but
its numbers are `uint64`, `int64` or `float64` as written. A round
trip through `encoding/json` turns every number into a `float64`.

### Why the body is dedented

The grammar lexer preserves each line's original whitespace prefix
(it needs godoc-level indentation to survive for nested YAML to
remain structurally valid). YAML in turn refuses tab indentation
and treats leading whitespace as structural. The dedent therefore
lives downstream of the lexer: strip the common leading-whitespace
prefix shared by every non-blank line, then substitute any residual
leading tabs with two spaces. Both petstore's `\t`-indented
Extensions block and the typed-nested test case using `  `
indentation parse identically through this pipeline.

### No name filtering at the wrapper

The wrapper applies no `x-*` filtering. Each consumer decides
whether to accept only `x-*` keys (via
`classify.IsAllowedExtension`) or to consume the full mapping. The
schema builder's call site applies the filter; the grammar lexer's
call site leaves it to the eventual Walker.Extension consumer.

### Error model

A malformed YAML body returns an error prefixed with `yaml:`, holding
the line and column relative to the body. It wraps the go-yaml
`*errors.Error`, minus the source excerpt that error prints. The grammar layer surfaces the failure as a
`CodeInvalidYAMLExtensions` diagnostic rather than a silent drop.
Empty body returns `(nil, nil)`.

## <a id="unmarshal-body"></a>§unmarshal-body — godoc → YAML → JSON for operation / meta bodies

`UnmarshalBody(body, unmarshal)` runs a raw godoc-comment YAML body
through the standard pipeline expected by every Swagger target that
consumes JSON-shape input:

1. `RemoveIndent` — strip the common indent godoc adds to every line
   and turn leading tabs into two-space sequences.
2. Decode into a `map[string]any`.
3. Marshal that map as JSON.
4. Hand the resulting JSON bytes to the caller's callback, typically
   a `*spec.<Target>.UnmarshalJSON` or a `json.Unmarshal` into a
   caller-provided struct.

Empty body returns nil — the caller's target is left untouched.

Used by the operations bridge (`swagger:operation` YAML body), the
meta bridge (`securityDefinitions`, `infoExtensions`, `extensions`
raw blocks), and any future target that needs the same shape.

## <a id="decode"></a>§decode — the decode options every body runs with

Every body is converted to JSON text by `codec.ToJSON` (`decode.go`),
with no Go value in between. A caller that needs a Go value
unmarshals that JSON with `encoding/json`, so a number is a `float64`.
The conversion runs with two parser options:

- `parser.WithAllowDuplicateMapKey` — a repeated key keeps its
  *first* value: `ToJSON` writes each member as the parse reaches it.
  Keys that differ only in type, such as `1` and `"1"`, write one JSON
  member name and count as one repeat.
- `parser.WithYAMLVersion(parser.YAML11)` — a body that names no
  version resolves its plain scalars as YAML 1.1, as
  `gopkg.in/yaml.v2` did, and a bare `<<` merges the mapping it names.

A mapping key is written as text, so `200:` under `responses` is the
member `"200"`. `UnmarshalBody` rejects a body that is not a mapping,
and `UnmarshalListBody` one that is not a sequence.

On an operation body, `ToJSON` takes about half the time of a decode
into `map[string]any` followed by `json.Marshal`, and allocates
about 5 KB instead of 98 KB.

| Scalar | YAML 1.1 (bodies) | YAML 1.2 |
|---|---|---|
| `0100` | `64` | `100` |
| `1_000` | `1000` | `"1_000"` |
| `1:30` | `90` | `"1:30"` |
| `yes`, `on`, `y` | `true` | `"yes"`, `"on"`, `"y"` |
| `0o17` | `"0o17"` | `15` |

The resolution applies to keys too: under 1.1, `y:` is the key
`"true"`. Quote such a key, or open the body with `%YAML 1.2` and
`---` to read that one body as YAML 1.2.

`.codescan.yaml` does not go through this package: `cliconf` reads
it as strict YAML 1.2, with no repeated key and no bare `<<`.

## <a id="dedent"></a>§dedent — leading-indent normalisation

Two dedent strategies coexist in this package, chosen per call site:

- **`RemoveIndent` (operation/meta path)** — expand-then-first-line
  dedent. Pass 1 expands the leading tabs of every non-blank line to
  two spaces (so tab- and space-indented lines are comparable); pass 2
  strips the first non-blank line's indent length from every line. The
  first-line strip width is preserved because the existing operation
  goldens depend on it. The up-front tab expansion (vs the older
  retab-only-the-post-strip-remainder) preserves the nesting of a
  gofmt-canonical swagger:operation body — 1-space prose keys
  interleaved with tab-prefixed value blocks; see `dedent.go`.
- **`normaliseExtensionBody` (typed-extensions path)** — common-prefix
  dedent. Strips the longest leading-whitespace run shared by every
  non-blank line. Required because extension bodies arrive with the
  full godoc indent preserved on every line (the lexer keeps `Token.Raw`
  for `yamlBody` blocks instead of `Token.Text`).

Both passes then call `retabLeading` / `replaceLeadingTabs` to
substitute residual leading tabs with two spaces — YAML refuses tab
indentation.

### Recognised whitespace tokens

`leadingIndent` recognises:

- space (` `)
- tab (`\t`)
- leading `/` characters that survive when the lexer hasn't stripped
  a godoc comment marker yet (`//`, `///`).

Unicode space separators (`\p{Zs}`) are not recognised: real Go
source uses ASCII whitespace. If a corpus surfaces that depends on
Unicode whitespace, reintroduce the branch in `isIndentSpace`.

## <a id="sibling-sub-parsers"></a>§sibling-sub-parsers — the `internal/parsers/<name>/` seam

This subpackage establishes a pattern: any future sub-language (enum
variant forms, richer example syntax, private-comment bodies, …)
gets its own `internal/parsers/<name>/` subpackage following the
same seam — narrow public surface, no transitive dependency from
`internal/parsers/grammar/` unless it is a deliberate carve-out
(documented in the importer's godoc).

## <a id="quirks-open"></a>§quirks-open — deferred follow-ups

- **Per-entry positions on extensions.** Today every Extension in a
  block shares the same `Pos` (the `extensions:` keyword's). LSP-grade
  per-entry positions ("`x-foo` at line 47 has malformed value")
  require decoding into `*yaml.Node`, walking the top level, and
  translating `node.Line` / `node.Column` (1-indexed relative to
  body) into absolute `token.Position`. Pick this up when LSP per-
  entry extension diagnostics become a real requirement.
- **Unicode whitespace in `leadingIndent`.** Reintroduce the
  `\p{Zs}` branch in `isIndentSpace` if a real corpus surfaces that
  depends on it.
