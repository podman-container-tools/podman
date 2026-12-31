// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package commands

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

// ServeCmd to serve one or several swagger specs with docs ui.
type ServeCmd struct {
	yamlflags.Flags
	withDiagnostics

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

	debounce time.Duration      // delay before a reload with --watch, defaultWatchDebounce when 0
	browse   func(string) error // opens a URL in a browser, webbrowser.Open when nil
}

// Execute the serve command.
func (s *ServeCmd) Execute(args []string) error {
	if len(args) == 0 {
		return errors.New("specify the spec to serve as argument to the serve command")
	}

	if s.DocURL != "" {
		log.Printf("warning: deprecated option --doc-url is ignored")
	}

	if s.Watch {
		for _, specPath := range args {
			if _, local := localFile(specPath); !local {
				return fmt.Errorf("--watch needs a local spec file: %s", specPath)
			}
		}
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

	var onDiagnostic func(analysis.Diagnostic)
	if s.Flatten {
		if onDiagnostic, err = s.diagnosticCallback(); err != nil {
			_ = listener.Close()

			return err
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	handler, visit, err := s.serveHandler(ctx, args, net.JoinHostPort(sh, strconv.Itoa(sp)), onDiagnostic)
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
		for _, specURL := range visit {
			log.Println("serving spec at", specURL)
		}

		return <-errFuture
	}

	if !s.NoOpen {
		s.openBrowser(visit[0])
	}

	log.Println("serving docs at", visit[0])

	return <-errFuture
}

// openBrowser opens the URL to visit in a browser.
//
// It logs a failure and does not return it: a container or a remote host has no browser, and can still serve the docs.
func (s *ServeCmd) openBrowser(visit string) {
	browse := s.browse
	if browse == nil {
		browse = webbrowser.Open
	}

	if err := browse(visit); err != nil {
		log.Printf("warning: cannot open a browser, use --no-open to skip this: %v", err)
	}
}

// serveHandler loads the specs and returns the handler serving them, and the URLs to visit on host.
//
// With --watch, the handler serves the specs reloaded after each change, until ctx is done.
//
// With --flatten, onDiagnostic receives the diagnostics of the flattener each time a spec loads.
func (s *ServeCmd) serveHandler(
	ctx context.Context, sources []string, host string, onDiagnostic func(analysis.Diagnostic),
) (http.Handler, []string, error) {
	if !s.Watch {
		specs, err := s.loadSpecs(sources, s.DocLoader(), onDiagnostic)
		if err != nil {
			return nil, nil, err
		}

		handler, visit := s.handler(specs, host)

		return handler, visit, nil
	}

	reload := func() (http.Handler, []string, error) {
		rec := newRecordingLoader(s.DocLoader())
		specs, err := s.loadSpecs(sources, rec.Load, onDiagnostic)
		if err != nil {
			return nil, rec.Files(), err
		}

		handler, _ := s.handler(specs, host)

		return handler, rec.Files(), nil
	}

	rec := newRecordingLoader(s.DocLoader())
	specs, err := s.loadSpecs(sources, rec.Load, onDiagnostic)
	if err != nil {
		return nil, nil, err
	}

	handler, visit := s.handler(specs, host)
	files := rec.Files()
	live := newLiveHandler(handler)
	watcher, err := newSpecWatcher(live, files, reload, s.debounce)
	if err != nil {
		return nil, nil, err
	}

	go func() {
		defer func() { _ = watcher.Close() }()
		watcher.Run(ctx)
	}()

	log.Println("watching", strings.Join(files, ", "))

	return live, visit, nil
}

// loadSpecs loads each spec with loadSpec. It stops at the first error, which contains the source of the spec.
func (s *ServeCmd) loadSpecs(
	sources []string, ldr loads.DocLoader, onDiagnostic func(analysis.Diagnostic),
) ([]servedSpec, error) {
	specs := make([]servedSpec, 0, len(sources))
	for _, source := range sources {
		doc, err := s.loadSpec(source, ldr, onDiagnostic)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", source, err)
		}
		specs = append(specs, servedSpec{source: source, doc: doc})
	}

	return specs, nil
}

// loadSpec loads the spec at specPath, flattens it with --flatten, and returns it as indented JSON.
//
// Flattening is minimal, as with swagger flatten: remote $ref's are imported into the definitions
// of the spec, and the rest of the spec is served as written.
//
// With --flatten, onDiagnostic receives the diagnostics of the flattener each time the spec loads: at startup, and on
// each reload with --watch.
//
// A non-nil ldr loads the spec and the documents its $ref's point to.
func (s *ServeCmd) loadSpec(specPath string, ldr loads.DocLoader, onDiagnostic func(analysis.Diagnostic)) ([]byte, error) {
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
			OnDiagnostic:          onDiagnostic,
		}); err != nil {
			return nil, err
		}
	}

	return json.MarshalIndent(specDoc.Spec(), "", "  ")
}

// handler builds the handler serving the specs and the doc UI, and returns the URLs to visit on host.
//
// There is one URL for the doc UI, or one for each spec with --no-ui.
//
// The title of the page is the title of the first spec. With several specs, the page has a selector.
func (s *ServeCmd) handler(specs []servedSpec, host string) (http.Handler, []string) {
	basePath := path.Join("/", s.BasePath)
	paths := specPaths(basePath, specs)
	handler := http.NotFoundHandler()
	var visit []string

	if s.NoUI {
		for _, specPath := range paths {
			visit = append(visit, visitURL(host, specPath))
		}
	} else {
		opts := []docui.Option{
			docui.WithUIBasePath(basePath),
			docui.WithUIPath(s.Path),
			docui.WithSpecURLs(specURLs(specs, paths)...),
		}

		if title, _ := specs[0].info(); title != "" {
			opts = append(opts, docui.WithUITitle(title))
		}

		if s.AssetsURL != "" {
			opts = append(opts, docui.WithUIAssetsURL(s.AssetsURL))
		}

		if s.Flavor == "swagger" {
			handler = docui.SwaggerUI(handler, opts...)
		} else {
			handler = docui.Redoc(handler, opts...)
		}

		visit = append(visit, visitURL(host, path.Join(basePath, s.Path)))
	}

	for i, spec := range specs {
		handler = docui.ServeSpec(spec.doc, handler, docui.WithSpecPath(paths[i]))
	}

	return handlers.CORS()(handler), visit
}

func visitURL(host, pth string) string {
	return (&url.URL{Scheme: "http", Host: host, Path: pth}).String()
}
