// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package scanner

import (
	"github.com/go-openapi/codegen/mangling"
)

// NewMangler returns the name mangler every builder uses.
//
// Three options keep the names codescan produced with github.com/go-openapi/swag/mangling:
//
//   - [mangling.WithInnerSymbolsAsSeparators] splits words on a symbol between letters or digits, so "net/http request"
//     is NetHTTPRequest, not NetSlashHTTPRequest.
//   - [mangling.WithASCIIFolding] is off: a Go identifier and a JSON name may hold any letter, and "Résumé" stays as
//     written.
//   - [mangling.WithKeepCapsRuns] keeps a word in upper case, so "api ACMEChallengeType" is APIACMEChallengeType.
//     Set titleCaseCapsRuns ([Options.TitleCaseCapsRuns]) to turn it off: APIAcmeChallengeType.
//
// Use [mangling.GoMangler.JSONName] for the JSON name of an interface method.
func NewMangler(titleCaseCapsRuns bool) mangling.GoMangler {
	return mangling.MakeGoMangler(mangling.WithManglerOptions(
		mangling.WithInnerSymbolsAsSeparators(true),
		mangling.WithASCIIFolding(false),
		mangling.WithKeepCapsRuns(!titleCaseCapsRuns),
	))
}
