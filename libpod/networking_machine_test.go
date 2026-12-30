//go:build !remote && (linux || freebsd)

package libpod

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.podman.io/common/libnetwork/types"
)

// fakeGvproxy keeps the exposed ports like the gvproxy forwarder api does, ports in busy cannot be bound.
func fakeGvproxy(t *testing.T, exposed map[string]bool, busy ...string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var port machineExpose
		if err := json.NewDecoder(r.Body).Decode(&port); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		key := port.Local + "/" + port.Protocol
		switch r.URL.Path {
		case "/expose":
			if slices.Contains(busy, key) {
				http.Error(w, "address already in use", http.StatusInternalServerError)
				return
			}
			exposed[key] = true
		case "/unexpose":
			if !exposed[key] {
				http.Error(w, "proxy not found", http.StatusInternalServerError)
				return
			}
			delete(exposed, key)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/"
}

func TestExposePortsFreesPortsOnError(t *testing.T) {
	tests := []struct {
		name  string
		ports []types.PortMapping
		busy  string
	}{
		{"error in the middle of a range", []types.PortMapping{{HostIP: "127.0.0.1", HostPort: 8000, Range: 5, Protocol: "tcp"}}, "127.0.0.1:8003/tcp"},
		{"error on the second protocol", []types.PortMapping{{HostIP: "127.0.0.1", HostPort: 8000, Range: 2, Protocol: "tcp,udp"}}, "127.0.0.1:8000/udp"},
		{"error on the second mapping", []types.PortMapping{
			{HostIP: "127.0.0.1", HostPort: 8000, Range: 2, Protocol: "tcp"},
			{HostIP: "127.0.0.1", HostPort: 9000, Range: 2, Protocol: "tcp"},
		}, "127.0.0.1:9001/tcp"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			exposed := map[string]bool{}
			url := fakeGvproxy(t, exposed, tt.busy)
			err := forwardPorts(t.Context(), http.DefaultClient, url, true, machinePorts(tt.ports))
			require.ErrorContains(t, err, "address already in use")
			assert.Empty(t, exposed)
		})
	}
}

func TestUnexposePortsContinuesOnError(t *testing.T) {
	exposed := map[string]bool{}
	url := fakeGvproxy(t, exposed)
	ports := machinePorts([]types.PortMapping{{HostIP: "127.0.0.1", HostPort: 8000, Range: 3, Protocol: "tcp"}})
	require.NoError(t, forwardPorts(t.Context(), http.DefaultClient, url, true, ports))
	require.Len(t, exposed, 3)

	delete(exposed, "127.0.0.1:8000/tcp")
	require.ErrorContains(t, forwardPorts(t.Context(), http.DefaultClient, url, false, ports), "proxy not found")
	assert.Empty(t, exposed)
}

// failingTransport counts the requests which never reach gvproxy.
type failingTransport struct{ requests int }

func (f *failingTransport) RoundTrip(*http.Request) (*http.Response, error) {
	f.requests++
	return nil, errors.New("connection refused")
}

func TestForwardPortsStopsWhenUnreachable(t *testing.T) {
	ports := machinePorts([]types.PortMapping{{HostIP: "127.0.0.1", HostPort: 8000, Range: 3, Protocol: "tcp"}})
	for _, expose := range []bool{true, false} {
		transport := &failingTransport{}
		err := forwardPorts(t.Context(), &http.Client{Transport: transport}, "http://gvproxy.invalid/", expose, ports)
		require.ErrorContains(t, err, "connection refused")
		assert.Equal(t, 1, transport.requests)
	}
}

func TestAnnotateGvproxyResponseError(t *testing.T) {
	const permDenied = "bind: permission denied"

	tests := []struct {
		name string
		body string
		// local is the host-side "ip:port" gvproxy was asked to bind.
		local string
		// wantHint is true when the macOS/gvproxy privileged-port hint is expected.
		wantHint bool
	}{
		{"privileged port on a specific IP returns the gvproxy hint", permDenied, "192.168.1.5:80", true},
		{"privileged port on an IPv6 address returns the gvproxy hint", permDenied, "[fe80::1]:443", true},
		{"privileged port without a host IP stays generic", permDenied, ":80", false},
		{"privileged port on 0.0.0.0 stays generic", permDenied, "0.0.0.0:80", false},
		{"privileged port on the IPv6 unspecified address stays generic", permDenied, "[::]:80", false},
		{"unprivileged port on a specific IP stays generic", permDenied, "192.168.1.5:8080", false},
		{"unrelated error on a specific privileged port stays generic", "some other failure", "192.168.1.5:80", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := annotateGvproxyResponseError(strings.NewReader(tt.body), machineExpose{Local: tt.local})
			require.Error(t, err)
			assert.Equal(t, tt.wantHint, strings.Contains(err.Error(), "gvproxy"))
			if tt.wantHint {
				// the hint must carry the actionable guidance, not just the word "gvproxy"
				assert.Contains(t, err.Error(), "without a host IP")
			}
			// The raw gvproxy response body is always preserved for debugging.
			assert.Contains(t, err.Error(), tt.body)
		})
	}
}

func TestAnnotateGvproxyResponseErrorEmptyBody(t *testing.T) {
	err := annotateGvproxyResponseError(strings.NewReader(""), machineExpose{Local: "192.168.1.5:80"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "could not read response")
}
