# go-yaml

<!-- Badges: status  -->
[![Tests][test-badge]][test-url] [![Coverage][cov-badge]][cov-url] [![CI vuln scan][vuln-scan-badge]][vuln-scan-url] [![CodeQL][codeql-badge]][codeql-url]
<!-- Badges: release & docker images  -->
<!-- Badges: code quality  -->
<!-- Badges: license & compliance -->
[![Release][release-badge]][release-url] [![CodeFactor Grade][codefactor-badge]][codefactor-url] [![License][license-badge]][license-url]
<!-- Badges: documentation & support -->
<!-- Badges: others & stats -->
[![Doc][doc-badge]][doc-url] [![GoDoc][godoc-badge]][godoc-url] [![Discord Channel][discord-badge]][discord-url] [![go version][goversion-badge]][goversion-url] ![Top language][top-badge] ![Commits since latest release][commits-badge]

**A Go library to work with YAML documents.**

## Why choose `go-openapi/go-yaml`

This library will prove useful when:

- You want a strict `YAML 1.2` parser, with control over the YAML idiom 
- You need a low-level API to parse or transform YAML documents
- You are constrained by memory: this library is particularly efficient on memory usage
- You need a fast and lossless way to convert JSON to YAML and back
- You want to use `YAMLPath` expressions
- You want to overcome classic limitations of native go types for numerical values
- You need a programmatic API to manipulate YAML documents, including custom tags
  and comments, with full control over the document layout and on-the-fly transformations

If you only need to hydrate Go values from YAML, and don't care about any of the above,
use [`go.yaml.in/yaml/v3`][goyamlv3] instead: it's stable, it's maintained, it works.

> `yaml/v3` is already [reasonably conformant to YAML 1.2][doc-conformance-suites],
> and we have tried hard to improve on that part. You may watch how conformance stands
> on various parsers [there][doc-consensus-report].

## Status

Early days. The API remains subject to changes.

> [!WARNING]
>
> This library is still in its early days.
>
> It is a hard fork of [`goccy/go-yaml`][upstream]. A lot of work has been issued on top of our fork point
> (`edee2f91616c6d73112a13e7c0dbde72ce938877`), and the exported API is still in flux.
>
> The [posture][doc-yamlposture] we have adopted for various YAML puzzles may be debatable and
> might need to be revisited.

See the activity of all go-openapi projects at a glance [here][dashboard-url].

Monitor all security fixes and releases at a glance [there][security-url].

## Motivation & goals

1. At `go-openapi` we consume and produce a lot of YAML. A typical API spec can be a fairly large document,
   so we need an efficient parser for those, both in terms of CPU cycles and memory.
2. We also face a lot of challenges when dealing with YAML that your typical go program won't care about,
   like keeping the order of keys, the comments, or supporting out-of-range numericals.

What we need is:

- a relatively fast, memory-efficient YAML parser, written in pure go
- a low-level API to parse, transform and render YAML streams
- ways to process YAML without the need for an intermediate Go value representation

In addition, we want this lib to bring tools for advanced work with YAML documents:

- a strict YAML 1.2 parser, with optional support for YAML 1.1
- full support of YAML constructs, including comments, aliases, tags, custom tags, non-scalar keys, directives etc
- _verbatim_ rendering of a parsed document, without loss (e.g. comments, layout style, indentation, ordering)

## Features

- full YAML 1.2 support, strict by default, with optionally relaxed constraints
- [codec](./codec) for go: `Unmarshal`,`Marshal`,`Decoder`,`Encoder`
  - also provides: fast, lossless transforms `ToJSON` (from YAML), `FromJSON` (to YAML) and a JSON tokenizer
- low-level API: [parser](./parser), [renderer](./ast/render.go) able to render a document _verbatim_, extract comments, etc
- document transforms (examples: colorizer, custom tag parser)
- YAML path [expressions](./expressions)
- programmatic document API via `ast` representation of a YAML document

See also our [documentation][doc-url] for a detailed presentation of these features, and the differences
with other libraries etc.

See the runnable examples in our [go doc][godoc-url] as well as the [commented examples][doc-examples] in the documentation.

## Performances

Our main design goal for this lib was to reduce _peak_ memory usage as much as we could,
as well as garbage.

Example: decoding YAML into a Go value.

Each library unmarshals each workload into an `any`, built with PGO from one shared profile. Times are the median of 6
runs; peak memory is the highest live heap during the decode.

| workload          | source   | time: go-openapi | v3     | goccy  | peak: go-openapi | v3       | goccy     |
|-------------------|---------:|-----------------:|-------:|-------:|-----------------:|---------:|----------:|
| azure_swagger     | 0.52 MiB |            26 ms |  36 ms |  54 ms |         2.39 MiB | 6.37 MiB | 17.13 MiB |
| canada_geometry   | 0.38 MiB |            20 ms |  45 ms |  39 ms |         0.56 MiB | 4.54 MiB | 12.75 MiB |
| citm_catalog      | 0.56 MiB |            61 ms |  60 ms | 107 ms |         4.88 MiB | 14.75 MiB | 35.83 MiB |
| citm_catalog_flow | 0.69 MiB |            62 ms |  64 ms | 107 ms |         4.81 MiB | 14.94 MiB | 41.83 MiB |
| commented_swagger | 0.57 MiB |            27 ms |  35 ms |  53 ms |         2.38 MiB | 6.76 MiB | 17.60 MiB |
| golang_source     | 3.61 MiB |           163 ms | 186 ms | 300 ms |         8.32 MiB | 38.07 MiB | 116.94 MiB |
| twitter_status    | 0.48 MiB |            29 ms |  35 ms |  56 ms |         1.76 MiB | 5.97 MiB | 14.89 MiB |

> `v3` is [`go.yaml.in/yaml/v3`][goyamlv3].
> `goccy` is upstream [github.com/goccy/go-yaml][upstream].

Our implementation of YAML decode brings only a modest time improvement compared to `yaml/v3` (e.g. 0 to 25% faster),
but with a massive reduction in memory activity (allocated garbage and peak memory).

Our peak stays near the size of the decoded Go value: the decoding process holds little besides its result.

citm_catalog is our least favourable workload for a decode into `any`: our time is on a par with v3's, 61 ms against 60 ms.
This workload is where `v3`'s parser shines:
it is simpler than ours and optimized specifically for decoding Go values,
whereas our parser pays the cost of full support for YAML features, even those not consumed by the decode use-case.

Decoding citm_catalog into its Go types, v3 takes 64 ms against our 81 ms, and goccy 134 ms. Our peak is 0.68 MiB,
against 11.31 MiB for v3 and 34.95 MiB for goccy: the decode builds no tree, so it holds little besides the 0.57 MiB
value it returns.

Encoding and converting go further.
`Marshal` writes the document as it walks the value, takes 39% to 52% of v3's time
and peaks between 1/10th to 1/30th of v3's live heap (6.1 MiB against 117 MiB on golang_source).

`FromJSON` reads JSON with the lexer of [go-openapi/core/json](https://github.com/go-openapi/core)
and takes 22% to 34% of the time of v3's route, `json.Unmarshal` then `Marshal`.

See [internal/benchmarks](./internal/benchmarks) for decoding into a struct, `ToJSON`, `FromJSON` and encoding, for
the command that reproduces these figures, and for how garbage collection decides the comparison: with the collector
off, v3's simpler parse decodes citm_catalog, its flow-style form and twitter_status faster than ours.

> Measured on 2026-11-28 with `go.yaml.in/yaml/v3` v3.0.6 and `github.com/goccy/go-yaml` v1.19.2,
> on an AMD Ryzen 7 5800X.

## Known limitations

By design limitations - they'll stay here:
- only support UTF-8 encoding
- a document is capped at 1 TiB
- a document is held whole in memory: a decoder reads its `io.Reader` one document at a time

> no UTF-16 support is offered: you need to encode any UTF-16 input prior to parsing.

Transitory limitations - we are currently working on those.

- `Decode` of a null into a non-nullable field (`int`, `string`, `bool`, a struct) leaves the field as it was and
  returns no error, so a fresh value reads as Go's zero value. No option yet rejects the null instead.

## Credits

This library was forked from the work started by [Masaaki Goshima (@goccy)][goccy],
which is maintained upstream at [github.com/goccy/go-yaml][upstream].

We are grateful to Masaaki for this great piece of work. This fork tries to remain faithful to its spirit:
an independent YAML 1.2 library that brings to go developers advanced insight into YAML subtleties.

Our work was also inspired by some of the ideas and designs proposed by:

- the [YAML Test Suite][conformance], by [`@ingydotnet`][ingydotnet].
  This inspired us a companion project to generate [Conformance Test Suites][conformance-gen], for YAML and JSON.
- [libfyaml][libfyaml](https://github.com/pantoniou/libfyaml), by [`@pantoniou`][pantoniou].
  Arguably one of the best YAML library out there (`C`). We've used it a lot as a yardstick to compare against.
- the [Perl reference parser][referenceparser], by [`@ingydotnet`][ingydotnet].
- [`go.yaml.in/yaml/v3`][goyamlv3], by the go-yaml contributors (originally [`@niemeyer`][niemeyer], with ported seminal work from `Kirill Simonov`)
- PyYAML for YAML 1.1 compatibility checks

## Reference

- [YAML 1.2 spec][yamlspec] (2021)
- [YAML 1.2 grammar][yamlgrammar]
- [YAML types][yamltypes] (2005-)

## License

Apache-2.0 — see [LICENSE](./LICENSE).

This is a hard fork of `goccy/go-yaml`, whose MIT licence permits it. That licence, and the terms of
every other component this library is built on, are recorded in the [NOTICE](./NOTICE).

<!-- Badges: status  -->
[test-badge]: https://github.com/go-openapi/go-yaml/actions/workflows/go-test.yml/badge.svg
[test-url]: https://github.com/go-openapi/go-yaml/actions/workflows/go-test.yml
[cov-badge]: https://codecov.io/gh/go-openapi/go-yaml/branch/master/graph/badge.svg
[cov-url]: https://codecov.io/gh/go-openapi/go-yaml
[vuln-scan-badge]: https://github.com/go-openapi/go-yaml/actions/workflows/scanner.yml/badge.svg
[vuln-scan-url]: https://github.com/go-openapi/go-yaml/actions/workflows/scanner.yml
[codeql-badge]: https://github.com/go-openapi/go-yaml/actions/workflows/codeql.yml/badge.svg
[codeql-url]: https://github.com/go-openapi/go-yaml/actions/workflows/codeql.yml
<!-- Badges: release & docker images  -->
[release-badge]: https://badge.fury.io/gh/go-openapi%2Fgo-yaml.svg
[release-url]: https://badge.fury.io/gh/go-openapi%2Fgo-yaml
<!-- Badges: code quality  -->
[codefactor-badge]: https://img.shields.io/codefactor/grade/github/go-openapi/go-yaml
[codefactor-url]: https://www.codefactor.io/repository/github/go-openapi/go-yaml
<!-- Badges: documentation & support -->
[doc-badge]: https://img.shields.io/badge/doc-site-blue?link=https%3A%2F%2Fgo-openapi.github.io%2Fgo-yaml%2F
[doc-url]: https://go-openapi.github.io/go-yaml
[doc-examples]: https://go-openapi.github.io/go-yaml/examples
[godoc-badge]: https://pkg.go.dev/badge/github.com/go-openapi/go-yaml
[godoc-url]: http://pkg.go.dev/github.com/go-openapi/go-yaml
[discord-badge]: https://img.shields.io/discord/1446918742398341256?logo=discord&label=discord&color=blue
[discord-url]: https://discord.gg/FfnFYaC3k5

<!-- Badges: license & compliance -->
[license-badge]: http://img.shields.io/badge/license-Apache%20v2-orange.svg
[license-url]: https://github.com/go-openapi/go-yaml/?tab=Apache-2.0-1-ov-file#readme
<!-- Badges: others & stats -->
[goversion-badge]: https://img.shields.io/github/go-mod/go-version/go-openapi/go-yaml
[goversion-url]: https://github.com/go-openapi/go-yaml/blob/master/go.mod
[top-badge]: https://img.shields.io/github/languages/top/go-openapi/go-yaml
[commits-badge]: https://img.shields.io/github/commits-since/go-openapi/go-yaml/latest
<!-- Organization docs -->
[contributing-doc-site]: https://go-openapi.github.io/doc-site/contributing/contributing/index.html
[maintainers-doc-site]: https://go-openapi.github.io/doc-site/maintainers/index.html
[style-doc-site]: https://go-openapi.github.io/doc-site/contributing/style/index.html
[doc-yamlposture]: https://go-openapi.github.io/go-yaml/about/posture/
[doc-conformance-suites]: https://go-openapi.github.io/go-yaml/conformance-suites/
[doc-consensus-report]: https://go-openapi.github.io/conformance-suites/reference/consensus/
[dashboard-url]: https://go-openapi.github.io/doc-site/dashboard
[security-url]: https://go-openapi.github.io/doc-site/security
<!-- Reference material -->
[yamlspec]: https://yaml.org/spec/1.2.2/
[yamltypes]: https://yaml.org/type/
[yamlgrammar]: https://github.com/yaml/yaml-grammar/blob/master/yaml-spec-1.2.yaml
<!-- Credits & mentions -->
[upstream]: https://github.com/goccy/go-yaml
[goyamlv3]: https://github.com/yaml/go-yaml
[libfyaml]: https://github.com/pantoniou/libfyaml
[conformance]: https://github.com/yaml/yaml-test-suite
[conformance-gen]: https://github.com/go-openapi/conformance-suites
[referenceparser]: https://github.com/ingydotnet/yaml-pp-p5
[goccy]: https://github.com/goccy
[ingydotnet]: https://github.com/ingydotnet
[niemeyer]: https://github.com/niemeyer
[pantoniou]: https://github.com/pantoniou
