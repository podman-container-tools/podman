// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package runtime

import (
	"context"

	"github.com/go-openapi/strfmt"
)

// A ClientAuthInfoWriterFunc converts a function to a request writer interface.
type ClientAuthInfoWriterFunc func(ClientRequest, strfmt.Registry) error

// AuthenticateRequest adds authentication data to the request.
func (fn ClientAuthInfoWriterFunc) AuthenticateRequest(req ClientRequest, reg strfmt.Registry) error {
	return fn(req, reg)
}

// A ClientAuthInfoWriter implementor knows how to write authentication info to a request.
type ClientAuthInfoWriter interface {
	AuthenticateRequest(ClientRequest, strfmt.Registry) error
}

// ClientAuthInfoWriterContext extends [ClientAuthInfoWriter] with the request context.
//
// The client runtime calls AuthenticateRequestContext when the writer implements it,
// and AuthenticateRequest otherwise.
//
// The context derives from the one passed to [ContextualTransport.SubmitContext], with the
// request timeout applied. Use it to bound a call to a token endpoint or a secret store:
// the time spent there counts against the request timeout.
//
// In v2, AuthenticateRequestContext will be folded into [ClientAuthInfoWriter];
// this interface is the v0.x bridge.
type ClientAuthInfoWriterContext interface {
	ClientAuthInfoWriter

	// AuthenticateRequestContext adds authentication data to the request, using ctx
	// for any call it needs to make.
	AuthenticateRequestContext(context.Context, ClientRequest, strfmt.Registry) error
}

// ClientAuthInfoWriterContextFunc converts a function to a [ClientAuthInfoWriterContext].
type ClientAuthInfoWriterContextFunc func(context.Context, ClientRequest, strfmt.Registry) error

// AuthenticateRequestContext adds authentication data to the request.
func (fn ClientAuthInfoWriterContextFunc) AuthenticateRequestContext(ctx context.Context, req ClientRequest, reg strfmt.Registry) error {
	return fn(ctx, req, reg)
}

// AuthenticateRequest calls fn with [context.Background].
//
// It is used by callers that only know [ClientAuthInfoWriter].
func (fn ClientAuthInfoWriterContextFunc) AuthenticateRequest(req ClientRequest, reg strfmt.Registry) error {
	return fn(context.Background(), req, reg)
}
