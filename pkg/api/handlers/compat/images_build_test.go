//go:build !remote && (linux || freebsd)

package compat

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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

// Covers https://github.com/containers/podman/issues/29687: processSecrets used to
// os.Rename the secret into the parent of the build context and never delete it.
// For local-API builds that parent is a user directory, not the builder scratch dir.
func TestProcessSecretsDoesNotLeavePlaintextInContextParent(t *testing.T) {
	parent := t.TempDir()
	contextDir := filepath.Join(parent, "ctx")
	anchorDir := filepath.Join(parent, "scratch")
	secretsDir := filepath.Join(anchorDir, buildSecretsDirName)
	require.NoError(t, os.MkdirAll(contextDir, 0o755))
	require.NoError(t, os.MkdirAll(anchorDir, 0o700))

	secretName := "podman-build-secret-test"
	secretPath := filepath.Join(contextDir, secretName)
	secretValue := []byte("s3cr3t-value")
	require.NoError(t, os.WriteFile(secretPath, secretValue, 0o600))

	secretsJSON := `["id=tok,src=` + secretName + `"]`
	query := &BuildQuery{Secrets: secretsJSON}
	queryValues := url.Values{"secrets": []string{secretsJSON}}

	secrets, err := processSecrets(query, contextDir, anchorDir, queryValues)
	require.NoError(t, err)
	require.Len(t, secrets, 1)

	assert.NoFileExists(t, secretPath, "secret must leave the build context")

	leftover, err := filepath.Glob(filepath.Join(parent, "podman-build-secret-*"))
	require.NoError(t, err)
	assert.Empty(t, leftover, "secret must not be left in the parent of the build context")

	srcPath := secretSrcPath(t, secrets[0])
	assert.Equal(t, filepath.Join(secretsDir, secretName), srcPath)
	got, err := os.ReadFile(srcPath)
	require.NoError(t, err)
	assert.Equal(t, secretValue, got)
}

func secretSrcPath(t *testing.T, secret string) string {
	t.Helper()
	for token := range strings.SplitSeq(secret, ",") {
		key, val, ok := strings.Cut(token, "=")
		if ok && key == "src" {
			return val
		}
	}
	t.Fatalf("secret %q has no src=", secret)
	return ""
}

func TestValidateSecretSrcName(t *testing.T) {
	assert.NoError(t, validateSecretSrcName("podman-build-secret-abc"))
	assert.NoError(t, validateSecretSrcName("subdir/secret"))
	assert.Error(t, validateSecretSrcName(""))
	assert.Error(t, validateSecretSrcName("."))
	assert.Error(t, validateSecretSrcName(".."))
	assert.Error(t, validateSecretSrcName("../escape"))
	assert.Error(t, validateSecretSrcName("foo/../../etc/passwd"))
}

func TestProcessSecretsAllowsRelativeSrcUnderContext(t *testing.T) {
	parent := t.TempDir()
	contextDir := filepath.Join(parent, "ctx")
	anchorDir := filepath.Join(parent, "scratch")
	subdir := filepath.Join(contextDir, "subdir")
	require.NoError(t, os.MkdirAll(subdir, 0o755))
	require.NoError(t, os.MkdirAll(anchorDir, 0o700))

	secretPath := filepath.Join(subdir, "token")
	secretValue := []byte("nested-secret")
	require.NoError(t, os.WriteFile(secretPath, secretValue, 0o600))

	secretsJSON := `["id=tok,src=subdir/token"]`
	query := &BuildQuery{Secrets: secretsJSON}
	queryValues := url.Values{"secrets": []string{secretsJSON}}

	secrets, err := processSecrets(query, contextDir, anchorDir, queryValues)
	require.NoError(t, err)
	require.Len(t, secrets, 1)

	assert.NoFileExists(t, secretPath)
	srcPath := secretSrcPath(t, secrets[0])
	assert.Equal(t, filepath.Join(anchorDir, buildSecretsDirName, "token"), srcPath)
	got, err := os.ReadFile(srcPath)
	require.NoError(t, err)
	assert.Equal(t, secretValue, got)
}

func TestProcessSecretsRejectsSymlinkSrc(t *testing.T) {
	parent := t.TempDir()
	contextDir := filepath.Join(parent, "ctx")
	anchorDir := filepath.Join(parent, "scratch")
	require.NoError(t, os.MkdirAll(contextDir, 0o755))
	require.NoError(t, os.MkdirAll(anchorDir, 0o700))

	target := filepath.Join(parent, "outside")
	require.NoError(t, os.WriteFile(target, []byte("outside-secret"), 0o600))
	linkPath := filepath.Join(contextDir, "podman-build-secret-link")
	require.NoError(t, os.Symlink(target, linkPath))

	secretsJSON := `["id=tok,src=podman-build-secret-link"]`
	query := &BuildQuery{Secrets: secretsJSON}
	queryValues := url.Values{"secrets": []string{secretsJSON}}

	_, err := processSecrets(query, contextDir, anchorDir, queryValues)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "must not be a symlink")
	assert.FileExists(t, linkPath)
}

func TestProcessSecretsRejectsDanglingSymlinkSrc(t *testing.T) {
	parent := t.TempDir()
	contextDir := filepath.Join(parent, "ctx")
	anchorDir := filepath.Join(parent, "scratch")
	require.NoError(t, os.MkdirAll(contextDir, 0o755))
	require.NoError(t, os.MkdirAll(anchorDir, 0o700))

	linkPath := filepath.Join(contextDir, "podman-build-secret-dangling")
	require.NoError(t, os.Symlink(filepath.Join(parent, "missing"), linkPath))

	secretsJSON := `["id=tok,src=podman-build-secret-dangling"]`
	query := &BuildQuery{Secrets: secretsJSON}
	queryValues := url.Values{"secrets": []string{secretsJSON}}

	_, err := processSecrets(query, contextDir, anchorDir, queryValues)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "must not be a symlink")
}
