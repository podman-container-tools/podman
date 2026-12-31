// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package extensions

// Extensions supported by go-swagger.
const (
	Class              = "x-class"               // class name used by discriminator
	DiscriminatorValue = "x-discriminator-value" // explicit value used by discriminator
	GoCustomTag        = "x-go-custom-tag"       // additional tag for serializers on struct fields
	GoName             = "x-go-name"             // name of the generated go variable
	GoType             = "x-go-type"             // reuse existing type (do not generate)
	IsNullable         = "x-isnullable"
	Nullable           = "x-nullable" // turns the schema into a pointer
	OmitEmpty          = "x-omitempty"
	Schemes            = "x-schemes" // additional schemes supported for operations (server generation)
	Order              = "x-order"   // sort order for properties (or any schema)
	GoJSONString       = "x-go-json-string"
	GoEnumCI           = "x-go-enum-ci"          // make string enumeration case-insensitive
	GoEnumVarNames     = "x-go-enum-varnames"    // names of the constants of an enum, one per value
	EnumVarNames       = "x-enum-varnames"       // same as x-go-enum-varnames, which wins when both are set
	EnumDescriptions   = "x-enum-descriptions"   // descriptions of the values of an enum, one per value
	GoEnumDesc         = "x-go-enum-desc"        // descriptions of the values of an enum, as written by codescan
	GoEnumType         = "x-go-enum-type"        // give an inline enum a defined type: a type name, or true
	GoServerStreaming  = "x-go-server-streaming" // stream multipart form payloads directly to server handlers
	GoFile             = "x-go-file"             // turn a formData string parameter into a file parameter
	GoCookie           = "x-go-cookie"           // read an API key from this cookie
	GoClientCert       = "x-go-client-cert"      // use the TLS certificate of the client as a credential
	GoOperationTag     = "x-go-operation-tag"    // additional tag to override generation in operation groups
	GoMap              = "x-go-map"              // render an object without properties as map[string]any, not any
)
