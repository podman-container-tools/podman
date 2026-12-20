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
	GoServerStreaming  = "x-go-server-streaming" // stream multipart form payloads directly to server handlers
	GoFile             = "x-go-file"             // turn a formData string parameter into a file parameter
	GoCookie           = "x-go-cookie"           // read an API key from this cookie
	GoClientCert       = "x-go-client-cert"      // use the TLS certificate of the client as a credential
	GoOperationTag     = "x-go-operation-tag"    // additional tag to override generation in operation groups
)
