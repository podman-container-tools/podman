// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

// Package selfupdate finds the latest go-swagger release on GitHub and replaces the running binary with it.
//
// It reads the latest tag from the redirect of /releases/latest, so it needs no GitHub API call. It downloads the
// single binary asset of the release and checks its SHA-256 against the checksums file of the same release.
package selfupdate

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"

	"golang.org/x/mod/semver"
)

const (
	// DefaultBaseURL is the GitHub repository that publishes the releases.
	DefaultBaseURL = "https://github.com/go-swagger/go-swagger"

	// ChecksumsAsset is the release asset that lists the SHA-256 of every other asset.
	ChecksumsAsset = "go-swagger-checksums.txt"

	maxBinarySize    = 256 << 20
	maxChecksumsSize = 1 << 20
	defaultTimeout   = 10 * time.Minute
)

var (
	// ErrNoRelease is returned when the latest release cannot be found.
	ErrNoRelease = errors.New("selfupdate: cannot find the latest release")

	// ErrChecksum is returned when a downloaded binary does not match the checksums file.
	ErrChecksum = errors.New("selfupdate: checksum mismatch")

	// ErrDownload is returned when an asset cannot be downloaded.
	ErrDownload = errors.New("selfupdate: download failed")

	// ErrVersion is returned when a version is not a semantic version.
	ErrVersion = errors.New("selfupdate: invalid version")
)

// Updater downloads go-swagger releases.
type Updater struct {
	baseURL string
	client  *http.Client
}

// Option configures an [Updater].
type Option func(*Updater)

// WithBaseURL sets the repository URL. The default is [DefaultBaseURL].
func WithBaseURL(u string) Option {
	return func(up *Updater) {
		up.baseURL = strings.TrimSuffix(u, "/")
	}
}

// WithHTTPClient sets the HTTP client. The default client times out after 10 minutes.
func WithHTTPClient(c *http.Client) Option {
	return func(up *Updater) {
		up.client = c
	}
}

// New returns an [Updater].
func New(opts ...Option) *Updater {
	u := &Updater{
		baseURL: DefaultBaseURL,
		client:  &http.Client{Timeout: defaultTimeout},
	}
	for _, apply := range opts {
		apply(u)
	}

	return u
}

// Latest returns the tag of the latest release, such as "v0.38.0".
//
// It reads the Location header of the redirect from /releases/latest to /releases/tag/{tag}.
func (u *Updater) Latest(ctx context.Context) (string, error) {
	client := *u.client
	client.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodHead, u.baseURL+"/releases/latest", nil)
	if err != nil {
		return "", err
	}

	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrNoRelease, err)
	}
	_ = resp.Body.Close()

	location := resp.Header.Get("Location")
	if location == "" {
		return "", fmt.Errorf("%w: no redirect from %s (status %d)", ErrNoRelease, req.URL, resp.StatusCode)
	}

	target, err := url.Parse(location)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrNoRelease, err)
	}

	dir, tag := path.Split(target.Path)
	if !strings.HasSuffix(dir, "/releases/tag/") || !semver.IsValid(tag) {
		return "", fmt.Errorf("%w: unexpected redirect to %q", ErrNoRelease, location)
	}

	return tag, nil
}

// Download returns the binary of release tag for goos and goarch, after it checks its SHA-256 against the
// checksums file of the release.
func (u *Updater) Download(ctx context.Context, tag, goos, goarch string) ([]byte, error) {
	asset := AssetName(goos, goarch)

	checksums, err := u.fetch(ctx, tag, ChecksumsAsset, maxChecksumsSize)
	if err != nil {
		return nil, err
	}

	want, err := findChecksum(checksums, asset)
	if err != nil {
		return nil, err
	}

	binary, err := u.fetch(ctx, tag, asset, maxBinarySize)
	if err != nil {
		return nil, err
	}

	got := sha256.Sum256(binary)
	if !bytes.Equal(got[:], want) {
		return nil, fmt.Errorf("%w: %s from %s has sha256 %x, the checksums file has %x", ErrChecksum, asset, tag, got, want)
	}

	return binary, nil
}

// AssetName returns the name of the single binary asset for goos and goarch.
//
// It must match the name_template of the release-single-binary archive in .goreleaser.yaml.
func AssetName(goos, goarch string) string {
	name := "swagger_" + goos + "_" + goarch
	if goos == "windows" {
		name += ".exe"
	}

	return name
}

func (u *Updater) fetch(ctx context.Context, tag, asset string, limit int64) ([]byte, error) {
	link := u.baseURL + "/releases/download/" + url.PathEscape(tag) + "/" + url.PathEscape(asset)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return nil, err
	}

	resp, err := u.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrDownload, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: %s: %s", ErrDownload, link, resp.Status)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %w", ErrDownload, link, err)
	}

	if int64(len(body)) > limit {
		return nil, fmt.Errorf("%w: %s is larger than %d bytes", ErrDownload, link, limit)
	}

	return body, nil
}

// findChecksum returns the SHA-256 of asset in a file written by sha256sum: one "{hex}  {name}" per line.
func findChecksum(checksums []byte, asset string) ([]byte, error) {
	scanner := bufio.NewScanner(bytes.NewReader(checksums))
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) != 2 || strings.TrimPrefix(fields[1], "*") != asset {
			continue
		}

		sum, err := hex.DecodeString(fields[0])
		if err != nil || len(sum) != sha256.Size {
			return nil, fmt.Errorf("%w: invalid entry for %s in %s", ErrChecksum, asset, ChecksumsAsset)
		}

		return sum, nil
	}

	return nil, fmt.Errorf("%w: no entry for %s in %s", ErrChecksum, asset, ChecksumsAsset)
}

// gitDescribe matches the suffix that "git describe" adds after the last tag: "-3-gabc1234".
var gitDescribe = regexp.MustCompile(`-[0-9]+-g[0-9a-f]+$`)

// Canonical returns version as a semantic version with a "v" prefix.
//
// A version from "git describe", such as "v0.38.0-3-gabc1234", is a build after v0.38.0. Semantic versioning reads it
// as a pre-release of v0.38.0, so Canonical drops the suffix and returns "v0.38.0".
func Canonical(version string) (string, error) {
	v := strings.TrimSpace(version)
	if v != "" && !strings.HasPrefix(v, "v") {
		v = "v" + v
	}
	v = gitDescribe.ReplaceAllString(v, "")

	if !semver.IsValid(v) {
		return "", fmt.Errorf("%w: %q", ErrVersion, version)
	}

	return v, nil
}

// Newer tells if candidate is a later version than current.
func Newer(current, candidate string) (bool, error) {
	cur, err := Canonical(current)
	if err != nil {
		return false, err
	}

	cand, err := Canonical(candidate)
	if err != nil {
		return false, err
	}

	return semver.Compare(cand, cur) > 0, nil
}
