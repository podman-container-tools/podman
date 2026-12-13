// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

// Package validate provides methods to validate a swagger specification,
// as well as tools to validate data against their schema.
//
// This package follows the Swagger 2.0 specification (aka OpenAPI 2.0):
// https://github.com/OAI/OpenAPI-Specification/blob/master/versions/2.0.md.
//
// # Validating a specification
//
// [Spec] and [SpecValidator.Validate] check a spec document (from JSON or YAML) in six stages:
//
//  1. the Swagger 2.0 JSON schema, which enforces most of the structure;
//  2. references: every $ref must resolve;
//  3. rules the JSON schema cannot express: paths and path parameters, parameters,
//     unique operation ids, security requirements, discriminators, required properties,
//     allOf ancestry and regular expressions;
//  4. default values, which must validate against their schema;
//  5. examples, which should validate against their schema;
//  6. unused definitions, parameters and responses, dubious $ref locations and names with line breaks.
//
// Defaults that fail are errors. Examples that fail are warnings, as are the checks of stage 6.
// A specification with warnings and no errors is valid.
//
// By default, validation stops after stage 1, 2 or 3 when that stage found errors.
// Use [SetContinueOnErrors] or [Opts].ContinueOnErrors to run every stage.
//
// The full list of checks, with the message each one produces, is in
// https://github.com/go-openapi/validate/blob/master/docs/SPEC_VALIDATION.md.
//
// Entry points:
//
//   - [Spec]
//   - [NewSpecValidator]
//   - [SpecValidator.Validate]
//
// # Validating a schema
//
// The schema validation toolkit validates data against JSON-schema-draft 04 schema.
//
// It is tested against the full json-schema-testing-suite (https://github.com/json-schema-org/JSON-Schema-Test-Suite),
// except for the optional part (bignum, ECMA regexp, ...).
//
// It supports the complete JSON-schema vocabulary, including keywords not supported by Swagger (e.g. additionalItems, ...)
//
// Entry points:
//
//   - [AgainstSchema]()
//   - ...
//
// # Known limitations
//
// With the current version of this package, the following aspects of swagger are not yet supported:
//
//   - Errors and warnings are not reported with a line number in the spec.
//   - Response examples are checked only for the application/json media type.
//   - Invalid numeric constraints (such as minimum) are not checked, except on default and example values.
//   - Patterns are compiled with Go regexp: a valid ECMA pattern that Go does not support is reported as invalid.
//   - Numbers larger than math.MaxFloat64 are not supported.
//
// Left out by design, rather than pending: a discriminator value is not checked against the schema
// names it may take. That clause of the swagger rule constrains an instance rather than the
// document, so there is nothing in a specification for [SpecValidator] to read, and checking it
// would mean resolving polymorphic payloads, which this package does not do.
package validate
