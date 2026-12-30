//go:build !remote && (linux || freebsd)

package compat

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
	"go.podman.io/common/pkg/config"
	"go.podman.io/podman/v6/version"
	"go.podman.io/storage/pkg/archive"
)

func TestCreateBuildOptionsUsesServerTmpDir(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("TMPDIR", tmpDir)

	apiVersion := version.APIVersion[version.Libpod][version.CurrentAPI].FinalizeVersion()
	for _, path := range []string{"/build", "/v" + apiVersion + "/libpod/build"} {
		t.Run(path, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, path, nil)
			options, cleanup, err := createBuildOptions(&BuildQuery{}, &config.Config{}, &BuildContext{}, nil, request)
			if cleanup != nil {
				t.Cleanup(cleanup)
			}
			require.NoError(t, err)
			require.Equal(t, tmpDir, options.SystemContext.BigFilesTemporaryDir)
		})
	}
}

// TestCreateBuildOptionsCompression checks that an API build resolves layer
// compression like the local build CLI: nothing is compressed by default, a
// configured gzip format does not turn compression on, and a compression format
// from the request or from a non-gzip containers.conf default forces it.
func TestCreateBuildOptionsCompression(t *testing.T) {
	level := 3
	requestLevel := 7

	for _, tc := range []struct {
		name  string
		query string
		conf  config.EngineConfig

		expectFormat  string
		expectLevel   *int
		expectForce   bool
		expectCompres archive.Compression
	}{
		{
			name:          "default build stays uncompressed",
			expectCompres: archive.Uncompressed,
		},
		{
			name:          "configured gzip format keeps the default uncompressed",
			conf:          config.EngineConfig{CompressionFormat: "gzip"},
			expectCompres: archive.Uncompressed,
		},
		{
			name:          "request compression format compresses and forces it",
			query:         "compressionFormat=zstd",
			expectFormat:  "zstd",
			expectForce:   true,
			expectCompres: archive.Gzip,
		},
		{
			name:          "request can disable forcing the compression format",
			query:         "compressionFormat=zstd&forceCompressionFormat=0",
			expectFormat:  "zstd",
			expectForce:   false,
			expectCompres: archive.Gzip,
		},
		{
			name:          "explicitly uncompressed request ignores the configured format",
			query:         "compression=0",
			conf:          config.EngineConfig{CompressionFormat: "zstd"},
			expectCompres: archive.Uncompressed,
		},
		{
			name:          "explicitly compressed request uses the configured format",
			query:         "compression=2",
			conf:          config.EngineConfig{CompressionFormat: "zstd"},
			expectFormat:  "zstd",
			expectForce:   true,
			expectCompres: archive.Gzip,
		},
		{
			name:          "configured non-gzip format compresses and forces it",
			conf:          config.EngineConfig{CompressionFormat: "zstd"},
			expectFormat:  "zstd",
			expectForce:   true,
			expectCompres: archive.Gzip,
		},
		{
			name:          "request compression format overrides the configured one",
			query:         "compressionFormat=gzip",
			conf:          config.EngineConfig{CompressionFormat: "zstd"},
			expectFormat:  "gzip",
			expectForce:   true,
			expectCompres: archive.Gzip,
		},
		{
			name:          "configured compression level is used when the request has none",
			conf:          config.EngineConfig{CompressionFormat: "zstd", CompressionLevel: &level},
			expectFormat:  "zstd",
			expectLevel:   &level,
			expectForce:   true,
			expectCompres: archive.Gzip,
		},
		{
			name:          "request compression level wins over the configured one",
			query:         "compressionFormat=zstd&compressionLevel=7",
			conf:          config.EngineConfig{CompressionFormat: "zstd", CompressionLevel: &level},
			expectFormat:  "zstd",
			expectLevel:   &requestLevel,
			expectForce:   true,
			expectCompres: archive.Gzip,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, "/build?"+tc.query, nil)
			query := &BuildQuery{CompressionFormat: request.URL.Query().Get("compressionFormat")}
			if raw := request.URL.Query().Get("compression"); raw != "" {
				compression, err := strconv.ParseUint(raw, 10, 64)
				require.NoError(t, err)
				query.Compression = compression
			}
			if raw := request.URL.Query().Get("compressionLevel"); raw != "" {
				lvl, err := strconv.Atoi(raw)
				require.NoError(t, err)
				query.CompressionLevel = &lvl
			}

			options, cleanup, err := createBuildOptions(query, &config.Config{Engine: tc.conf}, &BuildContext{}, request.URL.Query(), request)
			if cleanup != nil {
				t.Cleanup(cleanup)
			}
			require.NoError(t, err)

			if tc.expectFormat == "" {
				require.Nil(t, options.CompressionFormat)
			} else {
				require.NotNil(t, options.CompressionFormat)
				require.Equal(t, tc.expectFormat, options.CompressionFormat.Name())
			}
			require.Equal(t, tc.expectLevel, options.CompressionLevel)
			require.Equal(t, tc.expectForce, options.ForceCompressionFormat)
			require.Equal(t, tc.expectCompres, options.Compression)
		})
	}
}

func TestCreateBuildOptionsCompressionErrors(t *testing.T) {
	t.Run("uncompressed request with a format", func(t *testing.T) {
		request := httptest.NewRequest(http.MethodPost, "/build?compression=0&compressionFormat=zstd", nil)
		query := &BuildQuery{Compression: uint64(archive.Uncompressed), CompressionFormat: "zstd"}

		_, cleanup, err := createBuildOptions(query, &config.Config{}, &BuildContext{}, request.URL.Query(), request)
		if cleanup != nil {
			t.Cleanup(cleanup)
		}
		require.ErrorContains(t, err, "cannot be used together")
	})

	t.Run("invalid request format", func(t *testing.T) {
		values := url.Values{"compressionFormat": []string{"no-such-format"}}
		request := httptest.NewRequest(http.MethodPost, "/build?"+values.Encode(), nil)
		query := &BuildQuery{CompressionFormat: "no-such-format"}

		_, cleanup, err := createBuildOptions(query, &config.Config{}, &BuildContext{}, request.URL.Query(), request)
		if cleanup != nil {
			t.Cleanup(cleanup)
		}
		require.ErrorContains(t, err, "cannot find compressor")
	})

	t.Run("invalid configured format", func(t *testing.T) {
		request := httptest.NewRequest(http.MethodPost, "/build", nil)
		conf := &config.Config{Engine: config.EngineConfig{CompressionFormat: "no-such-format"}}

		_, cleanup, err := createBuildOptions(&BuildQuery{}, conf, &BuildContext{}, request.URL.Query(), request)
		if cleanup != nil {
			t.Cleanup(cleanup)
		}
		require.ErrorContains(t, err, "parsing compression_format from containers.conf")
	})
}
