//go:build !remote && (linux || freebsd)

package compat

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"
	"go.podman.io/common/pkg/config"
	"go.podman.io/podman/v6/pkg/api/handlers"
	"go.podman.io/podman/v6/pkg/api/handlers/utils"
	api "go.podman.io/podman/v6/pkg/api/types"
	"go.podman.io/podman/v6/version"
)

func TestCreateBuildOptionsUsesServerTmpDir(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("TMPDIR", tmpDir)

	apiVersion := version.APIVersion[version.Libpod][version.CurrentAPI].FinalizeVersion()
	for _, path := range []string{"/build", "/v" + apiVersion + "/libpod/build"} {
		t.Run(path, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, path, nil)
			options, cleanup, err := createBuildOptions(&BuildQuery{}, &BuildContext{}, nil, request)
			if cleanup != nil {
				t.Cleanup(cleanup)
			}
			require.NoError(t, err)
			require.Equal(t, tmpDir, options.SystemContext.BigFilesTemporaryDir)
		})
	}
}

func TestBuildExtraHosts(t *testing.T) {
	ctx := context.WithValue(t.Context(), api.DecoderKey, handlers.NewAPIDecoder())
	ctx = context.WithValue(ctx, api.CompatDecoderKey, handlers.NewCompatAPIDecoder())
	libpod := "/v" + version.APIVersion[version.Libpod][version.CurrentAPI].FinalizeVersion() + "/libpod/build"
	hosts := []string{"db:192.0.2.1", "web:2001:db8::2"}
	encoded := []string{`["db:192.0.2.1","web:2001:db8::2"]`}
	// Docker CLI converts '=' to ':' and strips address brackets before
	// sending extrahosts. Keep the original IPv6 spelling and repeated names.
	dockerHosts := []string{
		"myhost:192.168.0.1", "thathost:10.0.2.1", "host.and.domain.invalid:10.0.2.1",
		"anipv6host:2003:ab34:e::1", "ipv6local:::1", "ipv6local:0:0:0:0:0:0:0:1",
		"host.docker.internal:host-gateway",
	}

	for _, tt := range []struct {
		name    string
		path    string
		values  []string
		want    []string
		wantErr bool
	}{
		{"omitted", "/build", nil, nil, false},
		{"single", "/build", hosts[:1], hosts[:1], false},
		{"host gateway", "/build", []string{"db:host-gateway"}, []string{"db:host-gateway"}, false},
		{"repeated", "/v1.41/build", hosts, hosts, false},
		{"Docker CLI host formats", "/v1.44/build", dockerHosts, dockerHosts, false},
		{"missing separator", "/build", []string{"thathost-nosemicolon10.0.0.1"}, nil, true},
		{"hostname only", "/build", []string{"foo"}, nil, true},
		{"missing address", "/build", []string{"foo:"}, nil, true},
		{"missing hostname", "/build", []string{":127.0.0.1"}, nil, true},
		{"incomplete IPv4", "/build", []string{"foo:101.10.2"}, nil, true},
		{"multiple IPv6 compressions", "/build", []string{"foo:2001::1::3F"}, nil, true},
		{"invalid IPv6 loopback", "/build", []string{"anipv6host:::::1"}, nil, true},
		{"invalid IPv6 suffix", "/build", []string{"ipv6local:::0::"}, nil, true},
		{"JSON", "/build", encoded, hosts, false},
		{"JSON host aliases and gateway", "/build", []string{`["db;cache:host-gateway"]`}, []string{"db;cache:host-gateway"}, false},
		{"JSON empty array", "/build", []string{"[]"}, []string{}, false},
		{"JSON null", "/build", []string{" null "}, nil, false},
		{"JSON with whitespace", "/build", []string{"\n" + encoded[0] + " "}, hosts, false},
		{"JSON spaces around IP", "/build", []string{`["db: 192.0.2.1 ","web: 2001:db8::2"]`}, []string{"db: 192.0.2.1 ", "web: 2001:db8::2"}, false},
		{"space in JSON hostname", "/build", []string{`["db web:192.0.2.1"]`}, []string{"db web:192.0.2.1"}, false},
		{"control character in JSON hostname", "/build", []string{`["db\u0000:192.0.2.1"]`}, nil, true},
		{"space before plain IP", "/build", []string{"db: 192.0.2.1"}, nil, true},
		{"invalid second JSON host", "/build", []string{`["db:192.0.2.1","web:bad-ip"]`}, nil, true},
		{"newline in JSON host", "/build", []string{`["db:192.0.2.1\n"]`}, nil, true},
		{"invalid first host", "/build", []string{"myhost:192.notanipaddress.1", hosts[1]}, nil, true},
		{"newline after IP", "/build", []string{hosts[0] + "\n", hosts[1]}, nil, true},
		{"space in hostname", "/build", []string{"db web:192.0.2.1"}, nil, true},
		{"control character in hostname", "/build", []string{"db\x00:192.0.2.1"}, nil, true},
		{"empty", "/build", []string{""}, nil, true},
		{"malformed JSON", "/build", []string{`["db:192.0.2.1"`}, nil, true},
		{"truncated JSON before plain host", "/build", []string{`["db:192.0.2.1`, hosts[1]}, nil, true},
		{"truncated JSON after plain host", "/build", []string{hosts[0], `["web:2001:db8::2`}, nil, true},
		{"libpod JSON", libpod, encoded, hosts, false},
		{"libpod preserves whitespace", libpod, []string{`["db: 192.0.2.1"]`}, []string{"db: 192.0.2.1"}, false},
		{"libpod uses last value", libpod, []string{hosts[0], encoded[0]}, hosts, false},
		{"libpod rejects plain hosts", libpod, hosts, nil, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			params := url.Values{"extrahosts": tt.values}
			r := httptest.NewRequestWithContext(ctx, http.MethodPost, tt.path+"?"+params.Encode(), nil)
			values := r.URL.Query()
			query, err := parseBuildQuery(r, &config.Config{}, values)
			require.NoError(t, err)
			opts, cleanup, err := createBuildOptions(query, &BuildContext{}, values, r)
			if cleanup != nil {
				t.Cleanup(cleanup)
			}
			if tt.wantErr {
				require.Error(t, err)
				w := httptest.NewRecorder()
				utils.ProcessBuildError(w, err)
				require.Equal(t, http.StatusBadRequest, w.Code)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.want, opts.CommonBuildOpts.AddHost)
		})
	}
}

func TestBuildExtraHostsQueryKeyCase(t *testing.T) {
	// The case-insensitive schema decoder may populate AddHosts from either key.
	for _, value := range []string{"db:192.0.2.1", `["db:192.0.2.1"]`} {
		params := url.Values{"extrahosts": {value}, "EXTRAHOSTS": {"[]"}}
		for _, decoded := range []string{value, "[]"} {
			hosts, err := processExtraHosts(&BuildQuery{AddHosts: decoded}, params, false)
			require.NoError(t, err)
			require.Equal(t, []string{"db:192.0.2.1"}, hosts)
		}
	}
}
