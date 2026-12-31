// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package validate

import (
	"fmt"
	"net/http"

	"github.com/go-openapi/spec"
)

// declaredParams holds the parameters of one list, by location and name.
//
// HTTP header names are not case-sensitive, so the key of a header holds its canonical name. The
// value is the name as declared.
type declaredParams map[paramKey]string

// add records a parameter. It returns the name of the first parameter declared with the same key,
// if any.
func (d declaredParams) add(param *spec.Parameter) (first string, isDuplicate bool) {
	key := paramKey{in: param.In, name: param.Name}
	if param.In == swaggerHeader {
		key.name = http.CanonicalHeaderKey(param.Name)
	}

	first, isDuplicate = d[key]
	if !isDuplicate {
		d[key] = param.Name
	}

	return first, isDuplicate
}

// checkUniqueParams checks that the own parameters of an operation are unique by name and location.
//
// [analysis.Spec.ParamsFor] cannot tell: it returns one parameter for each name and location.
func (s *SpecValidator) checkUniqueParams(path, method string, op *spec.Operation) *Result {
	res := validatorPools.results.Borrow()
	declared := make(declaredParams, len(op.Parameters))

	for _, ppr := range op.Parameters {
		pr, red := paramHelp.resolveParam(path, method, op.ID, &ppr, s) //#nosec
		res.Merge(red)

		if pr == nil || pr.Name == "" { // a parameter with an empty name does not take part in the check
			continue
		}

		first, isDuplicate := declared.add(pr)
		if !isDuplicate {
			continue
		}

		at := s.parameterPath(path, method, pr.In, pr.Name)
		if first == pr.Name {
			res.addErrorsAt(at, duplicateParamNameMsg(pr.In, pr.Name, op.ID))
		} else {
			res.addErrorsAt(at, duplicateHeaderNameMsg(fmt.Sprintf("operation %q", op.ID), first, pr.Name))
		}
	}

	return res
}

// validateUniquePathItemParams checks that the parameters shared by the operations of a path are
// unique by name and location.
//
// An operation may declare one of them again: it overrides the parameter of the path item.
func (s *SpecValidator) validateUniquePathItemParams() *Result {
	res := validatorPools.results.Borrow()
	sp := s.spec.Spec()
	if s.expanded != nil {
		sp = s.expanded.Spec()
	}
	if sp == nil || sp.Paths == nil {
		return res
	}

	for _, path := range sortedKeys(sp.Paths.Paths) {
		params := sp.Paths.Paths[path].Parameters
		declared := make(declaredParams, len(params))

		for i, ppr := range params {
			// validateParameters gives the errors about broken parameters
			pr, _ := paramHelp.resolveParam(path, "", "", &ppr, s) //#nosec
			if pr == nil || pr.Name == "" {
				continue
			}

			first, isDuplicate := declared.add(pr)
			if !isDuplicate {
				continue
			}

			at := newPathSegments(swaggerPaths, path).child(swaggerParameters).itemAs(i, pr.Name)
			if first == pr.Name {
				res.addErrorsAt(at, duplicatePathItemParamNameMsg(pr.In, pr.Name, path))
			} else {
				res.addErrorsAt(at, duplicateHeaderNameMsg(fmt.Sprintf("path %q", path), first, pr.Name))
			}
		}
	}

	return res
}

// validateUniqueResponseHeaders checks that the header names of a response differ by more than case.
//
// A response given by $ref is checked once, where the document declares it.
func (s *SpecValidator) validateUniqueResponseHeaders() *Result {
	res := validatorPools.results.Borrow()
	sp := s.spec.Spec()
	if sp == nil {
		return res
	}

	for _, key := range sortedKeys(sp.Responses) {
		checkUniqueHeaders(newPathSegments(swaggerResponses, key), fmt.Sprintf("response %q", key), sp.Responses[key].Headers, res)
	}

	if sp.Paths == nil {
		return res
	}

	for _, path := range sortedKeys(sp.Paths.Paths) {
		pathItem := sp.Paths.Paths[path]
		operations := operationsOf(&pathItem)
		for _, method := range sortedKeys(operations) {
			op := operations[method]
			for _, response := range responsesOf(op) {
				checkUniqueHeaders(
					responsePath(path, method, response.code),
					fmt.Sprintf("response %s of operation %q", response.code, op.ID),
					response.resp.Headers, res,
				)
			}
		}
	}

	return res
}

func checkUniqueHeaders(at pathSegments, owner string, headers map[string]spec.Header, res *Result) {
	declared := make(map[string]string, len(headers))
	for _, name := range sortedKeys(headers) {
		canonical := http.CanonicalHeaderKey(name)
		if first, isDuplicate := declared[canonical]; isDuplicate {
			res.addErrorsAt(at.children(swaggerHeaders, name), duplicateHeaderNameMsg(owner, first, name))

			continue
		}
		declared[canonical] = name
	}
}
