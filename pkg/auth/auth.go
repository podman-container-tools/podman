package auth

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	helperclient "github.com/docker/docker-credential-helpers/client"
	dockerAPITypes "github.com/moby/moby/api/types/registry"
	"github.com/sirupsen/logrus"
	"go.podman.io/image/v5/docker/reference"
	imageAuth "go.podman.io/image/v5/pkg/docker/config"
	"go.podman.io/image/v5/pkg/shortnames"
	"go.podman.io/image/v5/pkg/sysregistriesv2"
	"go.podman.io/image/v5/types"
	"go.podman.io/storage/pkg/fileutils"
	"go.podman.io/storage/pkg/homedir"
)

// xRegistryAuthHeader is the key to the encoded registry authentication configuration in an http-request header.
// This header supports one registry per header occurrence. To support N registries provide N headers, one per registry.
// As of Docker API 1.40 and Libpod API 1.0.0, this header is supported by all endpoints.
const xRegistryAuthHeader = "X-Registry-Auth"

// xRegistryConfigHeader is the key to the encoded registry authentication configuration in an http-request header.
// This header supports N registries in one header via a Base64 encoded, JSON map.
// As of Docker API 1.40 and Libpod API 2.0.0, this header is supported by build endpoints.
const xRegistryConfigHeader = "X-Registry-Config"

// GetCredentials queries the http.Request for X-Registry-.* headers and extracts
// the necessary authentication information for libpod operations, possibly
// creating a config file. If that is the case, the caller must call RemoveAuthFile.
func GetCredentials(r *http.Request) (*types.DockerAuthConfig, string, error) {
	nonemptyHeaderValue := func(key string) ([]string, bool) {
		hdr := r.Header.Values(key)
		return hdr, len(hdr) > 0
	}
	var override *types.DockerAuthConfig
	var fileContents map[string]types.DockerAuthConfig
	var headerName string
	var err error
	if hdr, ok := nonemptyHeaderValue(xRegistryConfigHeader); ok {
		headerName = xRegistryConfigHeader
		override, fileContents, err = getConfigCredentials(r, hdr)
	} else if hdr, ok := nonemptyHeaderValue(xRegistryAuthHeader); ok {
		headerName = xRegistryAuthHeader
		override, fileContents, err = getAuthCredentials(hdr)
	} else {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", fmt.Errorf("failed to parse %q header for %s: %w", headerName, r.URL.String(), err)
	}

	var authFile string
	if fileContents == nil {
		authFile = ""
	} else {
		authFile, err = authConfigsToAuthFile(fileContents)
		if err != nil {
			return nil, "", fmt.Errorf("failed to parse %q header for %s: %w", headerName, r.URL.String(), err)
		}
	}
	return override, authFile, nil
}

// getConfigCredentials extracts one or more docker.AuthConfig from a request and its
// xRegistryConfigHeader value.  An empty key will be used as default while a named registry will be
// returned as types.DockerAuthConfig
func getConfigCredentials(r *http.Request, headers []string) (*types.DockerAuthConfig, map[string]types.DockerAuthConfig, error) {
	var auth *types.DockerAuthConfig
	configs := make(map[string]types.DockerAuthConfig)

	for _, h := range headers {
		param, err := base64.URLEncoding.DecodeString(h)
		if err != nil {
			return nil, nil, fmt.Errorf("failed to decode %q: %w", xRegistryConfigHeader, err)
		}

		ac := make(map[string]dockerAPITypes.AuthConfig)
		err = json.Unmarshal(param, &ac)
		if err != nil {
			return nil, nil, fmt.Errorf("failed to unmarshal %q: %w", xRegistryConfigHeader, err)
		}

		for k, v := range ac {
			configs[k] = dockerAuthToImageAuth(v)
		}
	}

	// Empty key implies no registry given in API
	if c, found := configs[""]; found {
		auth = &c
	}

	// Override any default given above if specialized credentials provided
	if registries, found := r.URL.Query()["registry"]; found {
		for _, r := range registries {
			for k, v := range configs {
				if strings.Contains(k, r) {
					v := v
					auth = &v
					break
				}
			}
			if auth != nil {
				break
			}
		}

		if auth == nil {
			logrus.Debugf("%q header found in request, but \"registry=%v\" query parameter not provided",
				xRegistryConfigHeader, registries)
		} else {
			logrus.Debugf("%q header found in request for username %q", xRegistryConfigHeader, auth.Username)
		}
	}

	return auth, configs, nil
}

// getAuthCredentials extracts one or more DockerAuthConfigs from an xRegistryAuthHeader
// value.  The header could specify a single-auth config in which case the
// first return value is set.  In case of a multi-auth header, the contents are
// returned in the second return value.
func getAuthCredentials(headers []string) (*types.DockerAuthConfig, map[string]types.DockerAuthConfig, error) {
	authHeader := headers[0]

	// First look for a multi-auth header (i.e., a map).
	authConfigs, err := parseMultiAuthHeader(authHeader)
	if err == nil {
		return nil, authConfigs, nil
	}

	// Fallback to looking for a single-auth header (i.e., one config).
	authConfig, err := parseSingleAuthHeader(authHeader)
	if err != nil {
		return nil, nil, err
	}
	return &authConfig, nil, nil
}

// MakeXRegistryConfigHeader returns a map with the "X-Registry-Config" header set, which can
// conveniently be used in the http stack.
func MakeXRegistryConfigHeader(sys *types.SystemContext, username, password string) (http.Header, error) {
	if sys == nil {
		sys = &types.SystemContext{}
	}
	authConfigs, err := getAllCredentials(sys)
	if err != nil {
		return nil, err
	}

	if username != "" {
		authConfigs[""] = types.DockerAuthConfig{
			Username: username,
			Password: password,
		}
	}

	if len(authConfigs) == 0 {
		return nil, nil
	}
	content, err := encodeMultiAuthConfigs(authConfigs)
	if err != nil {
		return nil, err
	}
	return http.Header{xRegistryConfigHeader: []string{content}}, nil
}

// MakeXRegistryAuthHeader returns a map with the "X-Registry-Auth" header set, which can
// conveniently be used in the http stack.
func MakeXRegistryAuthHeader(sys *types.SystemContext, username, password string) (http.Header, error) {
	if username != "" {
		return makeXRegistryAuthHeaderOverride(username, password)
	}

	if sys == nil {
		sys = &types.SystemContext{}
	}
	authConfigs, err := getAllCredentials(sys)
	if err != nil {
		return nil, err
	}
	content, err := encodeMultiAuthConfigs(authConfigs)
	if err != nil {
		return nil, err
	}
	return http.Header{xRegistryAuthHeader: []string{content}}, nil
}

// MakeXRegistryAuthHeaderForImage returns an "X-Registry-Auth" header for an
// operation against image. For references with an explicit registry, it first
// verifies that credentials for that registry can be resolved so that errors
// from its credential helper are not hidden; the header itself still carries
// credentials for all registries because the server may contact additional
// registries (for example, when resolving short names or registry mirrors).
func MakeXRegistryAuthHeaderForImage(sys *types.SystemContext, image, username, password string) (http.Header, error) {
	if username != "" {
		return makeXRegistryAuthHeaderOverride(username, password)
	}

	if sys == nil {
		sys = &types.SystemContext{}
	}
	image = strings.TrimPrefix(image, "docker://")
	if !shortnames.IsShortName(image) {
		if ref, err := reference.ParseNormalizedNamed(image); err == nil {
			if _, err := imageAuth.GetCredentialsForRef(sys, ref); err != nil {
				return nil, err
			}
		}
	}
	return MakeXRegistryAuthHeader(sys, "", "")
}

// makeXRegistryAuthHeaderOverride returns a single-auth "X-Registry-Auth"
// header for explicitly provided credentials.
func makeXRegistryAuthHeaderOverride(username, password string) (http.Header, error) {
	content, err := encodeSingleAuthConfig(types.DockerAuthConfig{Username: username, Password: password})
	if err != nil {
		return nil, err
	}
	return http.Header{xRegistryAuthHeader: []string{content}}, nil
}

// RemoveAuthfile is a convenience function that is meant to be called in a
// deferred statement. If non-empty, it removes the specified authfile and log
// errors.  It's meant to reduce boilerplate code at call sites of
// `GetCredentials`.
func RemoveAuthfile(authfile string) {
	if authfile == "" {
		return
	}
	if err := os.Remove(authfile); err != nil {
		logrus.Errorf("Removing temporary auth file %q: %v", authfile, err)
	}
}

// encodeSingleAuthConfig serializes the auth configuration as a base64 encoded JSON payload.
func encodeSingleAuthConfig(authConfig types.DockerAuthConfig) (string, error) {
	conf := imageAuthToDockerAuth(authConfig)
	buf, err := json.Marshal(conf)
	if err != nil {
		return "", err
	}
	return base64.URLEncoding.EncodeToString(buf), nil
}

// encodeMultiAuthConfigs serializes the auth configurations as a base64 encoded JSON payload.
func encodeMultiAuthConfigs(authConfigs map[string]types.DockerAuthConfig) (string, error) {
	confs := make(map[string]dockerAPITypes.AuthConfig)
	for registry, authConf := range authConfigs {
		confs[registry] = imageAuthToDockerAuth(authConf)
	}
	buf, err := json.Marshal(confs)
	if err != nil {
		return "", err
	}
	return base64.URLEncoding.EncodeToString(buf), nil
}

// authConfigsToAuthFile stores the specified auth configs in a temporary files
// and returns its path. The file can later be used as an auth file for contacting
// one or more container registries.  If tmpDir is empty, the system's default
// TMPDIR will be used.
func authConfigsToAuthFile(authConfigs map[string]types.DockerAuthConfig) (string, error) {
	// Initialize an empty temporary JSON file.
	tmpFile, err := os.CreateTemp("", "auth.json.")
	if err != nil {
		return "", err
	}
	if _, err := tmpFile.Write([]byte{'{', '}'}); err != nil {
		return "", fmt.Errorf("initializing temporary auth file: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		return "", fmt.Errorf("closing temporary auth file: %w", err)
	}
	authFilePath := tmpFile.Name()

	// Now use the c/image packages to store the credentials. It's battle
	// tested, and we make sure to use the same code as the image backend.
	sys := types.SystemContext{AuthFilePath: authFilePath}
	for authFileKey, config := range authConfigs {
		key := normalizeAuthFileKey(authFileKey)

		// Note that we do not validate the credentials here. We assume
		// that all credentials are valid. They'll be used on demand
		// later.
		if err := imageAuth.SetAuthentication(&sys, key, config.Username, config.Password); err != nil {
			return "", fmt.Errorf("storing credentials in temporary auth file (key: %q / %q, user: %q): %w", authFileKey, key, config.Username, err)
		}
	}

	return authFilePath, nil
}

// normalizeAuthFileKey takes an auth file key and converts it into a new-style credential key
// in the canonical format, as interpreted by c/image/pkg/docker/config.
func normalizeAuthFileKey(authFileKey string) string {
	stripped := strings.TrimPrefix(authFileKey, "http://")
	stripped = strings.TrimPrefix(stripped, "https://")

	if stripped != authFileKey { // URLs are interpreted to mean complete registries
		stripped, _, _ = strings.Cut(stripped, "/")
	}

	// Only non-namespaced registry names (or URLs) need to be normalized; repo namespaces
	// always use the simple format.
	switch stripped {
	case "registry-1.docker.io", "index.docker.io":
		return "docker.io"
	default:
		return stripped
	}
}

// dockerAuthToImageAuth converts a docker auth config to one we're using
// internally from c/image.  Note that the Docker types look slightly
// different, so we need to convert to be extra sure we're not running into
// undesired side-effects when unmarshalling directly to our types.
func dockerAuthToImageAuth(authConfig dockerAPITypes.AuthConfig) types.DockerAuthConfig {
	return types.DockerAuthConfig{
		Username:      authConfig.Username,
		Password:      authConfig.Password,
		IdentityToken: authConfig.IdentityToken,
	}
}

// reverse conversion of `dockerAuthToImageAuth`.
func imageAuthToDockerAuth(authConfig types.DockerAuthConfig) dockerAPITypes.AuthConfig {
	return dockerAPITypes.AuthConfig{
		Username:      authConfig.Username,
		Password:      authConfig.Password,
		IdentityToken: authConfig.IdentityToken,
	}
}

// parseSingleAuthHeader extracts a DockerAuthConfig from an xRegistryAuthHeader value.
// The header content is a single DockerAuthConfig.
func parseSingleAuthHeader(authHeader string) (types.DockerAuthConfig, error) {
	// Accept "null" and handle it as empty value for compatibility reason with Docker.
	// Some java docker clients pass this value, e.g. this one used in Eclipse.
	if len(authHeader) == 0 || authHeader == "null" {
		return types.DockerAuthConfig{}, nil
	}

	authConfig := dockerAPITypes.AuthConfig{}
	authJSON := base64.NewDecoder(base64.URLEncoding, strings.NewReader(authHeader))
	if err := json.NewDecoder(authJSON).Decode(&authConfig); err != nil {
		return types.DockerAuthConfig{}, err
	}
	return dockerAuthToImageAuth(authConfig), nil
}

// parseMultiAuthHeader extracts a DockerAuthConfig from an xRegistryAuthHeader value.
// The header content is a map[string]DockerAuthConfigs.
func parseMultiAuthHeader(authHeader string) (map[string]types.DockerAuthConfig, error) {
	// Accept "null" and handle it as empty value for compatibility reason with Docker.
	// Some java docker clients pass this value, e.g. this one used in Eclipse.
	if len(authHeader) == 0 || authHeader == "null" {
		return nil, nil
	}

	dockerAuthConfigs := make(map[string]dockerAPITypes.AuthConfig)
	authJSON := base64.NewDecoder(base64.URLEncoding, strings.NewReader(authHeader))
	if err := json.NewDecoder(authJSON).Decode(&dockerAuthConfigs); err != nil {
		return nil, err
	}

	// Now convert to the internal types.
	authConfigs := make(map[string]types.DockerAuthConfig)
	if len(dockerAuthConfigs) == 0 {
		return nil, nil
	}
	for server := range dockerAuthConfigs {
		authConfigs[server] = dockerAuthToImageAuth(dockerAuthConfigs[server])
	}
	return authConfigs, nil
}

// getAllCredentials returns credentials for all configured registries. It
// first tries containers/image's GetAllCredentials; if that fails (for example
// because a credential helper for one registry is unusable), it falls back to
// enumerating credentials tolerantly so that a single broken helper does not
// prevent forwarding the remaining credentials to the remote service.
func getAllCredentials(sys *types.SystemContext) (map[string]types.DockerAuthConfig, error) {
	authConfigs, err := imageAuth.GetAllCredentials(sys)
	if err == nil {
		return authConfigs, nil
	}
	logrus.Debugf("Error listing all credentials, retrying tolerantly: %v", err)
	return getAllCredentialsTolerant(sys)
}

// getAllCredentialsTolerant enumerates the registry keys that may hold
// credentials and resolves each one independently, skipping sources that
// fail so that one unusable credential helper does not hide the credentials
// for unrelated registries.
func getAllCredentialsTolerant(sys *types.SystemContext) (map[string]types.DockerAuthConfig, error) {
	keys, err := registryCredentialKeys(sys)
	if err != nil {
		return nil, err
	}
	allCreds := make(map[string]types.DockerAuthConfig)
	for key := range keys {
		creds, err := imageAuth.GetCredentials(sys, key)
		if err != nil {
			// Note: we rely on the logging in `GetCredentials`.
			logrus.Debugf("Error looking up credentials for %s: %v", key, err)
			continue
		}
		if creds != (types.DockerAuthConfig{}) {
			allCreds[key] = creds
		}
	}
	return allCreds, nil
}

// registryCredentialKeys returns the set of registry keys for which
// credentials may be configured, mirroring the enumeration performed by
// containers/image's GetAllCredentials.
func registryCredentialKeys(sys *types.SystemContext) (map[string]struct{}, error) {
	keys := make(map[string]struct{})
	helpers, err := sysregistriesv2.CredentialHelpers(sys)
	if err != nil {
		return nil, err
	}
	for _, helper := range helpers {
		if helper == sysregistriesv2.AuthenticationFileHelper {
			for _, path := range credentialAuthFilePaths(sys) {
				if err := addAuthFileCredentialKeys(keys, path); err != nil {
					return nil, err
				}
			}
			continue
		}
		listed, err := helperclient.List(helperclient.NewShellProgramFunc("docker-credential-" + helper))
		if err != nil {
			logrus.Debugf("Error listing credentials stored in credential helper %s: %v", helper, err)
			continue
		}
		for key := range listed {
			keys[key] = struct{}{}
		}
	}
	return keys, nil
}

// authFilePath identifies an auth file and whether it uses the legacy format.
type authFilePath struct {
	path         string
	legacyFormat bool
}

// credentialAuthFilePaths mirrors the auth file discovery performed by
// containers/image when looking up credentials.
func credentialAuthFilePaths(sys *types.SystemContext) []authFilePath {
	paths := []authFilePath{}
	pathToAuth, userSpecifiedPath, err := primaryAuthFilePath(sys)
	if err == nil {
		paths = append(paths, pathToAuth)
	} else {
		logrus.Warnf("%v: Trying to pull image in the event that it is a public image.", err)
	}
	if !userSpecifiedPath {
		homeDir := homedir.Get()
		xdgCfgHome := os.Getenv("XDG_CONFIG_HOME")
		if xdgCfgHome == "" {
			xdgCfgHome = filepath.Join(homeDir, ".config")
		}
		paths = append(paths, authFilePath{path: filepath.Join(xdgCfgHome, "containers", "auth.json")})
		if dockerConfig := os.Getenv("DOCKER_CONFIG"); dockerConfig != "" {
			paths = append(paths, authFilePath{path: filepath.Join(dockerConfig, "config.json")})
		} else {
			paths = append(paths, authFilePath{path: filepath.Join(homeDir, ".docker", "config.json")})
		}
		paths = append(paths, authFilePath{path: filepath.Join(homeDir, ".dockercfg"), legacyFormat: true})
	}
	return paths
}

// primaryAuthFilePath mirrors containers/image's getPathToAuth.
func primaryAuthFilePath(sys *types.SystemContext) (authFilePath, bool, error) {
	if sys != nil {
		if sys.AuthFilePath != "" && sys.DockerCompatAuthFilePath != "" {
			return authFilePath{}, false, errors.New("AuthFilePath and DockerCompatAuthFilePath can not be set simultaneously")
		}
		if sys.AuthFilePath != "" {
			return authFilePath{path: sys.AuthFilePath}, true, nil
		}
		if sys.DockerCompatAuthFilePath != "" {
			return authFilePath{path: sys.DockerCompatAuthFilePath}, true, nil
		}
		if sys.LegacyFormatAuthFilePath != "" {
			return authFilePath{path: sys.LegacyFormatAuthFilePath, legacyFormat: true}, true, nil
		}
		if sys.RootForImplicitAbsolutePaths != "" && runtime.GOOS == "linux" {
			return authFilePath{path: filepath.Join(sys.RootForImplicitAbsolutePaths, fmt.Sprintf("/run/containers/%d/auth.json", os.Getuid()))}, false, nil
		}
	}
	if runtime.GOOS != "linux" {
		return authFilePath{path: filepath.Join(homedir.Get(), ".config", "containers", "auth.json")}, false, nil
	}
	runtimeDir := os.Getenv("XDG_RUNTIME_DIR")
	if runtimeDir != "" {
		err := fileutils.Exists(runtimeDir)
		if errors.Is(err, fs.ErrNotExist) {
			return authFilePath{}, false, fmt.Errorf("%q directory set by $XDG_RUNTIME_DIR does not exist. Either create the directory or unset $XDG_RUNTIME_DIR.: %w", runtimeDir, err)
		}
		return authFilePath{path: filepath.Join(runtimeDir, "containers", "auth.json")}, false, nil
	}
	return authFilePath{path: fmt.Sprintf("/run/containers/%d/auth.json", os.Getuid())}, false, nil
}

// addAuthFileCredentialKeys adds the registry keys stored in an auth file to
// keys. Only the keys are needed; credential values are resolved later by
// imageAuth.GetCredentials. A missing file is not an error, but a file that
// cannot be read or parsed is reported so that malformed authentication
// configuration remains visible, matching containers/image's behavior.
func addAuthFileCredentialKeys(keys map[string]struct{}, path authFilePath) error {
	raw, err := os.ReadFile(path.path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("reading credentials file %q: %w", path.path, err)
	}
	if path.legacyFormat {
		var auths map[string]json.RawMessage
		if err := json.Unmarshal(raw, &auths); err != nil {
			return fmt.Errorf("parsing credentials file %q: %w", path.path, err)
		}
		for key := range auths {
			keys[normalizeCredentialKey(key, true)] = struct{}{}
		}
		return nil
	}
	var contents struct {
		Auths       map[string]json.RawMessage `json:"auths"`
		CredHelpers map[string]json.RawMessage `json:"credHelpers"`
	}
	if err := json.Unmarshal(raw, &contents); err != nil {
		return fmt.Errorf("parsing credentials file %q: %w", path.path, err)
	}
	for key := range contents.CredHelpers {
		keys[key] = struct{}{}
	}
	for key := range contents.Auths {
		keys[normalizeCredentialKey(key, false)] = struct{}{}
	}
	return nil
}

// normalizeCredentialKey normalizes an auth file key the same way
// containers/image does when enumerating credentials.
func normalizeCredentialKey(key string, legacyFormat bool) string {
	stripped := strings.TrimPrefix(key, "http://")
	stripped = strings.TrimPrefix(stripped, "https://")
	if legacyFormat || stripped != key {
		stripped, _, _ = strings.Cut(stripped, "/")
	}
	switch stripped {
	case "registry-1.docker.io", "docker.io", "index.docker.io":
		return "docker.io"
	default:
		return stripped
	}
}
