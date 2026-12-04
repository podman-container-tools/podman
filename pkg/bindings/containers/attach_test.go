package containers_test

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"go.podman.io/podman/v6/pkg/bindings"
	"go.podman.io/podman/v6/pkg/bindings/containers"
	"golang.org/x/term"
)

func TestExecStartAndAttachSharedConnection(t *testing.T) {
	fd := int(os.Stdin.Fd())
	var initialTerminal *term.State
	if term.IsTerminal(fd) {
		var err error
		initialTerminal, err = term.GetState(fd)
		if err != nil {
			t.Fatal(err)
		}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/_ping"):
			w.Header().Set("Libpod-API-Version", "6.0.0")
		case strings.HasSuffix(r.URL.Path, "/json"):
			fmt.Fprint(w, `{"ProcessConfig":{"tty":true}}`)
		case strings.HasSuffix(r.URL.Path, "/start"):
			var request struct {
				TTY bool `json:"Tty"`
			}
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Error(err)
				return
			}
			if !request.TTY {
				t.Error("exec start did not request the remote terminal")
			}
			if initialTerminal != nil {
				state, err := term.GetState(fd)
				if err != nil {
					t.Error(err)
				} else if !reflect.DeepEqual(state, initialTerminal) {
					t.Error("exec attach changed the local terminal state")
				}
			}
			conn, stream, err := http.NewResponseController(w).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			defer conn.Close()
			if err := conn.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
				t.Error(err)
				return
			}
			fmt.Fprint(stream, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: tcp\r\n\r\n")
			if err := stream.Flush(); err != nil {
				t.Error(err)
				return
			}
			// The client must close its write side for us to see EOF.
			if _, err := io.Copy(conn, stream); err != nil {
				t.Error(err)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	ctx, err := bindings.NewConnection(t.Context(), strings.Replace(server.URL, "http://", "tcp://", 1))
	if err != nil {
		t.Fatal(err)
	}
	conn, err := bindings.GetClient(ctx)
	if err != nil {
		t.Fatal(err)
	}
	transport := conn.Client.Transport
	attach := func(t *testing.T, input string) {
		t.Helper()
		var output bytes.Buffer
		opts := new(containers.ExecStartAndAttachOptions).
			WithDisableLocalTerminal(true).
			WithAttachInput(true).
			WithAttachOutput(true).
			WithInputStream(*bufio.NewReader(strings.NewReader(input))).
			WithOutputStream(&output)
		if err := containers.ExecStartAndAttach(ctx, input, opts); err != nil {
			t.Fatal(err)
		}
		if output.String() != input {
			t.Fatalf("exec output %q, want %q", output.String(), input)
		}
	}
	attach(t, "first")
	if conn.Client.Transport != transport {
		t.Fatal("exec attach replaced the shared HTTP transport")
	}
	t.Run("concurrent", func(t *testing.T) {
		for _, input := range []string{"second", "third"} {
			t.Run(input, func(t *testing.T) {
				t.Parallel()
				attach(t, input)
			})
		}
	})
}
