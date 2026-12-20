// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package commands

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"net/url"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fsnotify/fsnotify"

	"github.com/go-openapi/loads"
	"github.com/go-openapi/swag/loading"
)

// defaultWatchDebounce is how long --watch waits after the last change before it reloads.
//
// An editor save produces several events (write, chmod, or rename and create): the delay
// merges them into one reload.
const defaultWatchDebounce = 200 * time.Millisecond

// recordingLoader loads documents with another loader and records the local files it reads.
//
// The spec loader and the $ref resolver of [analysis.Flatten] both call it, so the recorded
// files are the root spec and, with --flatten, every file a $ref points to.
type recordingLoader struct {
	mu    sync.Mutex
	files map[string]struct{}
	next  loads.DocLoader
}

func newRecordingLoader(next loads.DocLoader) *recordingLoader {
	return &recordingLoader{
		files: make(map[string]struct{}),
		next:  next,
	}
}

// Load records pth when it is a local file, then loads it.
//
// It records the file before loading it, so a $ref to a file that does not exist yet is
// watched too.
func (r *recordingLoader) Load(pth string, opts ...loading.Option) (json.RawMessage, error) {
	if file, ok := localFile(pth); ok {
		r.mu.Lock()
		r.files[file] = struct{}{}
		r.mu.Unlock()
	}

	return r.next(pth, opts...)
}

// Files returns the recorded files, sorted.
func (r *recordingLoader) Files() []string {
	r.mu.Lock()
	defer r.mu.Unlock()

	files := make([]string, 0, len(r.files))
	for file := range r.files {
		files = append(files, file)
	}
	slices.Sort(files)

	return files
}

// localFile returns the absolute path of the file that pth designates, without its fragment.
//
// It returns false for a remote URL (any scheme but file://). A one-letter scheme is a Windows
// drive letter, not a scheme.
func localFile(pth string) (string, bool) {
	if i := strings.IndexByte(pth, '#'); i >= 0 {
		pth = pth[:i]
	}
	if pth == "" {
		return "", false
	}

	if u, err := url.Parse(pth); err == nil && len(u.Scheme) > 1 {
		if u.Scheme != "file" {
			return "", false
		}

		pth = u.Path
		if runtime.GOOS == "windows" {
			pth = strings.TrimPrefix(pth, "/") // file:///C:/x.yaml
		}
		pth = filepath.FromSlash(pth)
	}

	abs, err := filepath.Abs(pth)
	if err != nil {
		return "", false
	}

	return abs, true
}

// liveHandler serves with the handler last stored, so --watch can swap it while serving.
type liveHandler struct {
	current atomic.Pointer[http.Handler]
}

func newLiveHandler(h http.Handler) *liveHandler {
	l := &liveHandler{}
	l.Store(h)

	return l
}

func (l *liveHandler) Store(h http.Handler) {
	l.current.Store(&h)
}

func (l *liveHandler) ServeHTTP(rw http.ResponseWriter, r *http.Request) {
	(*l.current.Load()).ServeHTTP(rw, r)
}

// reloadFunc loads the spec again. It returns the handler to serve it and the files it read.
//
// On error, it still returns the files read so far.
type reloadFunc func() (http.Handler, []string, error)

// specWatcher reloads the spec when one of the files it was built from changes.
//
// It watches the directories of these files, not the files: editors often save by writing a
// temporary file and renaming it over the original, which drops a watch set on the file itself.
type specWatcher struct {
	watcher  *fsnotify.Watcher
	live     *liveHandler
	reload   reloadFunc
	debounce time.Duration
	files    map[string]struct{}
	dirs     map[string]struct{}
}

func newSpecWatcher(live *liveHandler, files []string, reload reloadFunc, debounce time.Duration) (*specWatcher, error) {
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, err
	}

	if debounce <= 0 {
		debounce = defaultWatchDebounce
	}

	w := &specWatcher{
		watcher:  watcher,
		live:     live,
		reload:   reload,
		debounce: debounce,
		files:    make(map[string]struct{}),
		dirs:     make(map[string]struct{}),
	}
	w.setFiles(files)

	return w, nil
}

// Close stops watching.
func (w *specWatcher) Close() error {
	return w.watcher.Close()
}

// Run reloads the spec on changes until ctx is done or the watcher is closed.
func (w *specWatcher) Run(ctx context.Context) {
	timer := time.NewTimer(w.debounce)
	timer.Stop()

	for {
		select {
		case <-ctx.Done():
			return

		case event, ok := <-w.watcher.Events:
			if !ok {
				return
			}
			if event.Op == fsnotify.Chmod {
				continue
			}
			if _, watched := w.files[watchKey(event.Name)]; !watched {
				continue
			}

			timer.Reset(w.debounce)

		case err, ok := <-w.watcher.Errors:
			if !ok {
				return
			}
			log.Printf("watch: %v", err)

		case <-timer.C:
			w.reloadSpec()
		}
	}
}

func (w *specWatcher) reloadSpec() {
	handler, files, err := w.reload()
	if err != nil {
		// keep watching the files of the last good spec, and the new ones read before the error
		w.setFiles(append(files, w.watchedFiles()...))
		log.Printf("reload failed, still serving the previous spec: %v", err)

		return
	}

	w.live.Store(handler)
	w.setFiles(files)
	log.Println("reloaded spec")
}

func (w *specWatcher) watchedFiles() []string {
	files := make([]string, 0, len(w.files))
	for file := range w.files {
		files = append(files, file)
	}

	return files
}

// watchKey returns the path under which specWatcher knows a file.
//
// On Windows it is in lower case: go-openapi/spec resolves a $ref to a path in lower case, while
// the file events have the case of the file system.
func watchKey(file string) string {
	file = filepath.Clean(file)
	if runtime.GOOS == "windows" {
		return strings.ToLower(file)
	}

	return file
}

// setFiles sets the files to watch, and watches their directories.
func (w *specWatcher) setFiles(files []string) {
	w.files = make(map[string]struct{}, len(files))
	dirs := make(map[string]struct{}, len(files))
	for _, file := range files {
		key := watchKey(file)
		w.files[key] = struct{}{}
		dirs[filepath.Dir(key)] = struct{}{}
	}

	for dir := range w.dirs {
		if _, keep := dirs[dir]; !keep {
			_ = w.watcher.Remove(dir)
			delete(w.dirs, dir)
		}
	}

	for dir := range dirs {
		if _, ok := w.dirs[dir]; ok {
			continue
		}
		if err := w.watcher.Add(dir); err != nil {
			log.Printf("watch: cannot watch %s: %v", dir, err)

			continue
		}
		w.dirs[dir] = struct{}{}
	}
}
