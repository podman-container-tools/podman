package utils

import "testing"

func TestTokenRepoTag(t *testing.T) {
	for _, tc := range []struct {
		in, repo, tag string
		wantErr       bool
	}{
		{"quay.io/foo/bar:latest", "quay.io/foo/bar", "latest", false},
		{"localhost:5000/foo:v1", "localhost:5000/foo", "v1", false},
		{"localhost:5000/foo", "localhost:5000/foo", "<none>", false},
		{"localhost/foo@sha256:0123456789012345678901234567890123456789012345678901234567890123", "localhost/foo", "<none>", false},
		{"<none>:<none>", "<none>", "<none>", false},
		{"INVALID::REF", "<none>", "<none>", true},
	} {
		repo, tag, err := TokenRepoTag(tc.in)
		if (err != nil) != tc.wantErr {
			t.Errorf("%q: err = %v, wantErr = %v", tc.in, err, tc.wantErr)
			continue
		}
		if repo != tc.repo || tag != tc.tag {
			t.Errorf("%q: got (%q, %q), want (%q, %q)", tc.in, repo, tag, tc.repo, tc.tag)
		}
	}
}
