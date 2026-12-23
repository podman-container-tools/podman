package manifest

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"go.podman.io/podman/v6/pkg/domain/entities"
)

const testManifestID = "d663aec000356e278e0840ee7df81a955092b8763c49868e985d3fa29cf07382"

func TestListReporterFormatting(t *testing.T) {
	ts := time.Date(2026, 11, 15, 12, 30, 0, 0, time.UTC).Unix()
	summary := entities.ImageSummary{
		ID:      testManifestID,
		Created: ts,
		Size:    1536,
		Digest:  "sha256:20b959ad5960230b65a77b746bdbf5d991ade4d7a129c2554e167acdcc990531",
	}

	trunc := listReporter{summary: summary, noTrunc: false}
	if got := trunc.ID(); got != testManifestID[:12] {
		t.Errorf("truncated ID() = %q, want %q", got, testManifestID[:12])
	}

	full := listReporter{summary: summary, noTrunc: true}
	wantFull := "sha256:" + testManifestID
	if got := full.ID(); got != wantFull {
		t.Errorf("no-trunc ID() = %q, want %q", got, wantFull)
	}

	prefixed := listReporter{summary: entities.ImageSummary{ID: "sha256:" + testManifestID}, noTrunc: true}
	if got := prefixed.ID(); got != wantFull {
		t.Errorf("prefixed no-trunc ID() = %q, want %q", got, wantFull)
	}

	wantCreatedAt := "2026-11-15 12:30:00 +0000 UTC"
	if got := trunc.CreatedAt(); got != wantCreatedAt {
		t.Errorf("CreatedAt() = %q, want %q", got, wantCreatedAt)
	}
	if got := trunc.CreatedTime(); got != wantCreatedAt {
		t.Errorf("CreatedTime() = %q, want %q", got, wantCreatedAt)
	}
	if got := trunc.Size(); got != "1.54 kB" {
		t.Errorf("Size() = %q, want %q", got, "1.54 kB")
	}
}

func TestBuildManifestRowsAndOutputs(t *testing.T) {
	summaries := []*entities.ImageSummary{
		{
			ID:       "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			Created:  1700000000,
			RepoTags: []string{"localhost/older:v1"},
		},
		{
			ID:       testManifestID,
			Created:  1700000500,
			RepoTags: []string{"localhost/multi:v1", "localhost/multi:v2", "localhost/multi@sha256:0123456789012345678901234567890123456789012345678901234567890123"},
		},
		{
			ID:      "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
			Created: 1700000200,
		},
	}

	rows, err := buildManifestRows(summaries, false)
	if err != nil {
		t.Fatalf("buildManifestRows failed: %v", err)
	}
	// Expect newest first: multi:v1, multi:v2 (untagged digest omitted since tagged exist), <none>, older:v1
	if len(rows) != 4 {
		t.Fatalf("got %d rows, want 4", len(rows))
	}
	if rows[0].Repository != "localhost/multi" || rows[0].Tag != "v1" {
		t.Errorf("row[0] = (%q, %q), want (localhost/multi, v1)", rows[0].Repository, rows[0].Tag)
	}
	if rows[1].Repository != "localhost/multi" || rows[1].Tag != "v2" {
		t.Errorf("row[1] = (%q, %q), want (localhost/multi, v2)", rows[1].Repository, rows[1].Tag)
	}
	if rows[2].Repository != "<none>" || rows[2].Tag != "<none>" {
		t.Errorf("row[2] = (%q, %q), want (<none>, <none>)", rows[2].Repository, rows[2].Tag)
	}
	if rows[3].Repository != "localhost/older" || rows[3].Tag != "v1" {
		t.Errorf("row[3] = (%q, %q), want (localhost/older, v1)", rows[3].Repository, rows[3].Tag)
	}

	// Quiet IDs should deduplicate multi-tagged manifests.
	var idBuf bytes.Buffer
	if err := writeManifestIDs(&idBuf, rows); err != nil {
		t.Fatalf("writeManifestIDs failed: %v", err)
	}
	gotIDs := strings.Split(strings.TrimSpace(idBuf.String()), "\n")
	if len(gotIDs) != 3 {
		t.Fatalf("got %d unique IDs (%v), want 3", len(gotIDs), gotIDs)
	}
	if gotIDs[0] != testManifestID[:12] {
		t.Errorf("first ID = %q, want %q", gotIDs[0], testManifestID[:12])
	}

	// Quiet IDs with --no-trunc should include sha256: prefix and full ID.
	fullRows, err := buildManifestRows(summaries, true)
	if err != nil {
		t.Fatalf("buildManifestRows(noTrunc=true) failed: %v", err)
	}
	var fullIDBuf bytes.Buffer
	if err := writeManifestIDs(&fullIDBuf, fullRows); err != nil {
		t.Fatalf("writeManifestIDs(noTrunc=true) failed: %v", err)
	}
	gotFullIDs := strings.Split(strings.TrimSpace(fullIDBuf.String()), "\n")
	if len(gotFullIDs) != 3 || gotFullIDs[0] != "sha256:"+testManifestID {
		t.Errorf("full IDs = %v, want first=%q", gotFullIDs, "sha256:"+testManifestID)
	}

	// Empty JSON output should marshal as [] rather than null.
	var emptyBuf bytes.Buffer
	if err := writeManifestJSON(&emptyBuf, nil); err != nil {
		t.Fatalf("writeManifestJSON(nil) failed: %v", err)
	}
	if got := strings.TrimSpace(emptyBuf.String()); got != "[]" {
		t.Errorf("empty JSON = %q, want []", got)
	}

	// Non-empty JSON should match podman images JSON schema.
	var jsonBuf bytes.Buffer
	if err := writeManifestJSON(&jsonBuf, rows[:1]); err != nil {
		t.Fatalf("writeManifestJSON failed: %v", err)
	}
	var decoded []map[string]any
	if err := json.Unmarshal(jsonBuf.Bytes(), &decoded); err != nil {
		t.Fatalf("invalid JSON output: %v", err)
	}
	if len(decoded) != 1 || decoded[0]["Id"] != testManifestID || decoded[0]["Repository"] != "localhost/multi" || decoded[0]["Tag"] != "v1" {
		t.Errorf("unexpected JSON output: %+v", decoded)
	}
}
