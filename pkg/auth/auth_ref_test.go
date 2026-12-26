package auth

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.podman.io/image/v5/types"
)

// authFileSystemContext returns a SystemContext pointing at a temporary
// auth/config file with the provided contents.
func authFileSystemContext(t *testing.T, contents string) *types.SystemContext {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	require.NoError(t, os.WriteFile(path, []byte(contents), 0o600))
	return &types.SystemContext{AuthFilePath: path}
}

// decodeMultiAuthHeader decodes an X-Registry-Auth header containing a map of
// registry credentials.
func decodeMultiAuthHeader(t *testing.T, header http.Header) map[string]types.DockerAuthConfig {
	t.Helper()
	encoded := header.Get(xRegistryAuthHeader)
	require.NotEmpty(t, encoded)
	raw, err := base64.URLEncoding.DecodeString(encoded)
	require.NoError(t, err)
	configs := make(map[string]types.DockerAuthConfig)
	require.NoError(t, json.Unmarshal(raw, &configs))
	return configs
}

func TestMakeXRegistryAuthHeaderForImageUnrelatedHelper(t *testing.T) {
	sys := authFileSystemContext(t, `{
		"credHelpers": {"gcr.io": "doesnotexist"},
		"auths": {"quay.io": {"auth": "cXVheTp0b3A="}}
	}`)

	for _, image := range []string{"quay.io/libpod/alpine", "docker://quay.io/libpod/alpine"} {
		header, err := MakeXRegistryAuthHeaderForImage(sys, image, "", "")
		require.NoError(t, err, image)
		configs := decodeMultiAuthHeader(t, header)
		require.Contains(t, configs, "quay.io")
		assert.Equal(t, types.DockerAuthConfig{Username: "quay", Password: "top"}, configs["quay.io"])
		assert.NotContains(t, configs, "gcr.io")
	}
}

func TestMakeXRegistryAuthHeaderForImageRelevantHelperMissing(t *testing.T) {
	sys := authFileSystemContext(t, `{"credHelpers": {"gcr.io": "doesnotexist"}}`)

	_, err := MakeXRegistryAuthHeaderForImage(sys, "gcr.io/foo", "", "")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "docker-credential-doesnotexist")
}

func TestMakeXRegistryAuthHeaderForImageCredentialHelper(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("credential helper executables are not supported on Windows")
	}
	installCredentialHelpers(t, map[string]string{
		"testhelper": `#!/bin/sh
cat >/dev/null
printf '%s' '{"Username":"helperuser","Secret":"helpersecret"}'
`,
	})
	sys := authFileSystemContext(t, `{"credHelpers": {"gcr.io": "testhelper"}}`)

	header, err := MakeXRegistryAuthHeaderForImage(sys, "gcr.io/foo", "", "")
	require.NoError(t, err)
	configs := decodeMultiAuthHeader(t, header)
	require.Contains(t, configs, "gcr.io")
	assert.Equal(t, types.DockerAuthConfig{Username: "helperuser", Password: "helpersecret"}, configs["gcr.io"])
}

func TestMakeXRegistryAuthHeaderForImageMultipleHelpers(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("credential helper executables are not supported on Windows")
	}
	marker := filepath.Join(t.TempDir(), "helpers.log")
	t.Setenv("PODMAN_TEST_HELPER_MARKER", marker)
	installCredentialHelpers(t, map[string]string{
		"alpha": `#!/bin/sh
echo alpha >> "$PODMAN_TEST_HELPER_MARKER"
cat >/dev/null
printf '%s' '{"Username":"alphauser","Secret":"alphapass"}'
`,
		"beta": `#!/bin/sh
echo beta >> "$PODMAN_TEST_HELPER_MARKER"
cat >/dev/null
printf '%s' '{"Username":"betauser","Secret":"betapass"}'
`,
	})
	sys := authFileSystemContext(t, `{
		"credHelpers": {
			"quay.io": "alpha",
			"gcr.io": "beta",
			"example.com": "doesnotexist"
		}
	}`)

	// All resolvable credentials are forwarded so the server can select the
	// right registry (short names, mirrors, rewrites). Only the credentials
	// whose helper cannot be executed are omitted.
	header, err := MakeXRegistryAuthHeaderForImage(sys, "quay.io/libpod/alpine", "", "")
	require.NoError(t, err)
	configs := decodeMultiAuthHeader(t, header)
	assert.Equal(t, types.DockerAuthConfig{Username: "alphauser", Password: "alphapass"}, configs["quay.io"])
	assert.Equal(t, types.DockerAuthConfig{Username: "betauser", Password: "betapass"}, configs["gcr.io"])
	assert.NotContains(t, configs, "example.com")

	// Helpers may legitimately run more than once: the requested registry is
	// checked up front, credentials are enumerated strictly, and enumeration
	// is retried tolerantly when a helper fails. Assert on the set of invoked
	// helpers rather than exact counts or order.
	invocations, err := os.ReadFile(marker)
	require.NoError(t, err)
	invoked := make(map[string]bool)
	for name := range strings.FieldsSeq(string(invocations)) {
		invoked[name] = true
	}
	assert.Equal(t, map[string]bool{"alpha": true, "beta": true}, invoked)
}

func TestMakeXRegistryAuthHeaderForImageShortName(t *testing.T) {
	// Short names are resolved by the server, which may use different
	// registries.conf and short-name configuration than the client. The
	// client must therefore forward credentials for all registries without
	// resolving the name itself.
	sys := authFileSystemContext(t, `{
		"credHelpers": {"gcr.io": "doesnotexist"},
		"auths": {"docker.io": {"auth": "ZG9ja2VyOnRvcA=="}}
	}`)

	header, err := MakeXRegistryAuthHeaderForImage(sys, "alpine", "", "")
	require.NoError(t, err)
	configs := decodeMultiAuthHeader(t, header)
	require.Contains(t, configs, "docker.io")
	assert.Equal(t, types.DockerAuthConfig{Username: "docker", Password: "top"}, configs["docker.io"])
	assert.NotContains(t, configs, "gcr.io")
}

func TestMakeXRegistryAuthHeaderForImageShortNameBrokenHelper(t *testing.T) {
	// For a short name, the client cannot know which registry the server will
	// select, so it must not resolve the name locally. If the credential
	// helper configured for the registry the server ends up selecting is
	// unusable, its credentials are skipped during tolerant enumeration and
	// the operation proceeds without them (the registry will reject the
	// request if credentials are actually required). This is a known
	// limitation: the broken-helper error cannot be attributed to the
	// requested registry on the client.
	sys := authFileSystemContext(t, `{
		"credHelpers": {"docker.io": "doesnotexist"},
		"auths": {"quay.io": {"auth": "cXVheTp0b3A="}}
	}`)

	header, err := MakeXRegistryAuthHeaderForImage(sys, "alpine", "", "")
	require.NoError(t, err)
	configs := decodeMultiAuthHeader(t, header)
	assert.NotContains(t, configs, "docker.io")
	assert.Equal(t, types.DockerAuthConfig{Username: "quay", Password: "top"}, configs["quay.io"])
}

func TestMakeXRegistryAuthHeaderForImageForwardsAllRegistries(t *testing.T) {
	// Credentials for registries other than the requested one must still be
	// forwarded: the server may contact them via mirrors or rewrites that are
	// only configured on the server.
	sys := authFileSystemContext(t, `{
		"credHelpers": {"gcr.io": "doesnotexist"},
		"auths": {
			"quay.io": {"auth": "cXVheTp0b3A="},
			"mirror.example.com": {"auth": "bWlycm9yOnB3"}
		}
	}`)

	header, err := MakeXRegistryAuthHeaderForImage(sys, "quay.io/libpod/alpine", "", "")
	require.NoError(t, err)
	configs := decodeMultiAuthHeader(t, header)
	assert.Equal(t, types.DockerAuthConfig{Username: "quay", Password: "top"}, configs["quay.io"])
	assert.Equal(t, types.DockerAuthConfig{Username: "mirror", Password: "pw"}, configs["mirror.example.com"])
}

func TestMakeXRegistryAuthHeaderForImageDifferentRegistriesConf(t *testing.T) {
	// The client's registries.conf must not influence which credentials are
	// resolved for an explicitly qualified reference.
	sys := authFileSystemContext(t, `{
		"credHelpers": {"gcr.io": "doesnotexist"},
		"auths": {"quay.io": {"auth": "cXVheTp0b3A="}}
	}`)
	sys.RegistriesDirPath = t.TempDir()

	header, err := MakeXRegistryAuthHeaderForImage(sys, "quay.io/libpod/alpine", "", "")
	require.NoError(t, err)
	configs := decodeMultiAuthHeader(t, header)
	assert.Equal(t, types.DockerAuthConfig{Username: "quay", Password: "top"}, configs["quay.io"])
}

func TestMakeXRegistryAuthHeaderForImageMalformedAuthFile(t *testing.T) {
	// A malformed authentication file is a genuine configuration error and
	// must remain visible even though unrelated credential helpers are
	// tolerated.
	sys := authFileSystemContext(t, `{"credHelpers": {"gcr.io": "doesnotexist"}, @invalid`)

	_, err := MakeXRegistryAuthHeaderForImage(sys, "quay.io/libpod/alpine", "", "")
	require.Error(t, err)
}

func TestMakeXRegistryAuthHeaderForImageExplicitCredentials(t *testing.T) {
	sys := authFileSystemContext(t, `{"credHelpers": {"gcr.io": "doesnotexist"}}`)

	header, err := MakeXRegistryAuthHeaderForImage(sys, "gcr.io/foo", "user", "pass")
	require.NoError(t, err)
	authConfig, err := parseSingleAuthHeader(header.Get(xRegistryAuthHeader))
	require.NoError(t, err)
	assert.Equal(t, types.DockerAuthConfig{Username: "user", Password: "pass"}, authConfig)
}

// installCredentialHelpers writes executable docker-credential-<name> scripts
// into a temporary directory and prepends it to PATH.
func installCredentialHelpers(t *testing.T, helpers map[string]string) {
	t.Helper()
	dir := t.TempDir()
	for name, script := range helpers {
		path := filepath.Join(dir, "docker-credential-"+name)
		require.NoError(t, os.WriteFile(path, []byte(script), 0o755))
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}
