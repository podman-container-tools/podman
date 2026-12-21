// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package commands

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/gorilla/handlers"
	"github.com/toqueteos/webbrowser"

	"github.com/go-openapi/analysis"
	"github.com/go-openapi/loads"
	"github.com/go-openapi/runtime/server-middleware/docui"
	"github.com/go-openapi/swag/netutils"

	"github.com/go-swagger/go-swagger/cmd/swagger/internal/yamlflags"
)

const defaultSpecDoc = "swagger.json"

// ServeCmd to serve a swagger spec with docs ui.
type ServeCmd struct {
	yamlflags.Flags

	BasePath  string `description:"the base path to serve the spec and UI at"                                        long:"base-path"`
	Flavor    string `choice:"redoc"                                                                                 choice:"swagger"                                                    default:"redoc" description:"the flavor of docs, can be swagger or redoc" long:"flavor" short:"F"`
	DocURL    string `description:"override the url which takes a url query param to render the doc ui (deprecated)" long:"doc-url"`
	AssetsURL string `description:"override the js assets url for the given doc flavor"                              long:"assets-url"`
	NoOpen    bool   `description:"when present won't open the browser to show the url"                              long:"no-open"`
	NoUI      bool   `description:"when present, only the swagger spec will be served"                               long:"no-ui"`
	Flatten   bool   `description:"when present, flatten the swagger spec before serving it"                         long:"flatten"`
	Port      int    `description:"the port to serve this site"                                                      env:"PORT"                                                          long:"port"     short:"p"`
	Host      string `default:"0.0.0.0"                                                                              description:"the interface to serve this site, defaults to 0.0.0.0" env:"HOST"      long:"host"`
	Path      string `default:"docs"                                                                                 description:"the uri path at which the docs will be served"         long:"path"`
	Watch     bool   `description:"reload the spec when its file, or with --flatten a file it references, changes"   long:"watch"`

	debounce time.Duration // delay before a reload with --watch, defaultWatchDebounce when 0
}

// Execute the serve command.
func (s *ServeCmd) Execute(args []string) error {
	if len(args) == 0 {
		return errors.New("specify the spec to serve as argument to the serve command")
	}

	if s.DocURL != "" {
		log.Printf("warning: deprecated option --doc-url is ignored")
	}

	specPath := args[0]
	if _, local := localFile(specPath); s.Watch && !local {
		return errors.New("--watch needs a local spec file")
	}

	listener, err := net.Listen("tcp4", net.JoinHostPort(s.Host, strconv.Itoa(s.Port))) //nolint:noctx // that's ok for a demo server
	if err != nil {
		return err
	}
	sh, sp, err := netutils.SplitHostPort(listener.Addr().String())
	if err != nil {
		return err
	}
	if sh == "0.0.0.0" {
		sh = "localhost"
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	handler, visit, err := s.serveHandler(ctx, specPath, net.JoinHostPort(sh, strconv.Itoa(sp)))
	if err != nil {
		_ = listener.Close()

		return err
	}

	errFuture := make(chan error)
	go func() {
		docServer := new(http.Server)
		docServer.SetKeepAlivesEnabled(true)
		docServer.Handler = handler

		errFuture <- docServer.Serve(listener)
	}()

	if s.NoUI {
		log.Println("serving spec at", visit)

		return <-errFuture
	}

	if !s.NoOpen {
		if err := webbrowser.Open(visit); err != nil {
			return err
		}
	}

	log.Println("serving docs at", visit)

	return <-errFuture
}

// serveHandler loads the spec at specPath and returns the handler serving it, and the URL to visit on host.
//
// With --watch, the handler serves the spec reloaded after each change, until ctx is done.
func (s *ServeCmd) serveHandler(ctx context.Context, specPath, host string) (http.Handler, string, error) {
	if !s.Watch {
		specJSON, err := s.loadSpec(specPath, s.DocLoader())
		if err != nil {
			return nil, "", err
		}

		handler, visit := s.handler(specJSON, host)

		return handler, visit, nil
	}

	reload := func() (http.Handler, []string, error) {
		rec := newRecordingLoader(s.DocLoader())
		specJSON, err := s.loadSpec(specPath, rec.Load)
		if err != nil {
			return nil, rec.Files(), err
		}

		handler, _ := s.handler(specJSON, host)

		return handler, rec.Files(), nil
	}

	rec := newRecordingLoader(s.DocLoader())
	specJSON, err := s.loadSpec(specPath, rec.Load)
	if err != nil {
		return nil, "", err
	}

	handler, visit := s.handler(specJSON, host)
	files := rec.Files()
	live := newLiveHandler(handler)
	watcher, err := newSpecWatcher(live, files, reload, s.debounce)
	if err != nil {
		return nil, "", err
	}

	go func() {
		defer func() { _ = watcher.Close() }()
		watcher.Run(ctx)
	}()

	log.Println("watching", strings.Join(files, ", "))

	return live, visit, nil
}

// loadSpec loads the spec at specPath, flattens it with --flatten, and returns it as indented JSON.
//
// Flattening is minimal, as with swagger flatten: remote $ref's are imported into the definitions
// of the spec, and the rest of the spec is served as written.
//
// A non-nil ldr loads the spec and the documents its $ref's point to.
func (s *ServeCmd) loadSpec(specPath string, ldr loads.DocLoader) ([]byte, error) {
	specDoc, err := loads.Spec(specPath, s.LoaderOptions(ldr)...)
	if err != nil {
		return nil, err
	}

	if s.Flatten {
		if err := analysis.Flatten(analysis.FlattenOpts{
			Spec:                  analysis.New(specDoc.Spec()),
			BasePath:              specDoc.SpecFilePath(),
			Minimal:               true,
			PathLoaderWithOptions: ldr,
		}); err != nil {
			return nil, err
		}
	}

	return json.MarshalIndent(specDoc.Spec(), "", "  ")
}

// handler builds the handler serving the spec and the doc UI, and returns the URL to visit on host.
//
// The URL is the doc UI's, or the spec's with --no-ui.
func (s *ServeCmd) handler(specJSON []byte, host string) (http.Handler, string) {
	basePath := s.BasePath
	if basePath == "" {
		basePath = "/"
	}
	specPath := path.Join(basePath, defaultSpecDoc)

	handler := http.NotFoundHandler()
	visit := &url.URL{Scheme: "http", Host: host, Path: specPath}

	if !s.NoUI {
		opts := []docui.Option{
			docui.WithUIBasePath(basePath),
			docui.WithUIPath(s.Path),
			docui.WithSpecURL(specPath),
		}

		if s.AssetsURL != "" {
			opts = append(opts, docui.WithUIAssetsURL(s.AssetsURL))
		}

		if s.Flavor == "swagger" {
			handler = docui.SwaggerUI(handler, opts...)
		} else {
			handler = docui.Redoc(handler, opts...)
		}

		visit.Path = path.Join(basePath, s.Path)
	}

	return handlers.CORS()(docui.ServeSpec(specJSON, handler, docui.WithSpecPath(specPath))), visit.String()
}
