// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package loading

import (
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
)

// resource is an opened document, ready to be read.
type resource struct {
	io.ReadCloser

	// contentType is the Content-Type header of an http response. It is empty for a local file.
	contentType string
}

// openRemote sends a GET request for pth and returns the body of the response.
//
// The timeout set with [WithTimeout] covers the whole exchange, including reading the body:
// it is released when the returned resource is closed.
func (ho httpOptions) openRemote(pth string) (*resource, error) {
	ctx, cancel := context.Background(), context.CancelFunc(func() {})
	if ho.httpTimeout > 0 {
		ctx, cancel = context.WithTimeout(ctx, ho.httpTimeout)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, pth, nil)
	if err != nil {
		cancel()

		return nil, err
	}

	if ho.basicAuthUsername != "" && ho.basicAuthPassword != "" {
		req.SetBasicAuth(ho.basicAuthUsername, ho.basicAuthPassword)
	}

	for key, val := range ho.customHeaders {
		req.Header.Set(key, val)
	}

	if ho.negotiate && req.Header.Get("Accept") == "" {
		req.Header.Set("Accept", AcceptHeader)
	}

	client := ho.client
	if client == nil {
		client = http.DefaultClient
	}

	resp, err := client.Do(req) //nolint:bodyclose // the body is closed by closeBody on error, else by the caller
	if err != nil {
		cancel()

		return nil, err
	}

	if resp.StatusCode != http.StatusOK {
		closeBody(resp.Body)
		cancel()

		return nil, fmt.Errorf("could not access document at %q [%s]: %w", pth, resp.Status, ErrLoader)
	}

	return &resource{
		ReadCloser:  &cancelOnClose{ReadCloser: resp.Body, cancel: cancel},
		contentType: resp.Header.Get("Content-Type"),
	}, nil
}

// cancelOnClose releases the context of an http request when its response body is closed.
type cancelOnClose struct {
	io.ReadCloser

	cancel context.CancelFunc
}

func (c *cancelOnClose) Close() error {
	defer c.cancel()

	return c.ReadCloser.Close()
}

func closeBody(body io.Closer) {
	if err := body.Close(); err != nil {
		log.Println(err)
	}
}
