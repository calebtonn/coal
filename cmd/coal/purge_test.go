package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/calebtonn/coal/internal/manifest"
	"github.com/calebtonn/coal/internal/metrics"
	"github.com/calebtonn/coal/internal/store"
)

// blindOf computes the salted blind hash of body the way the store does.
func blindOf(t *testing.T, home, body string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(home, "config.json"))
	must(t, err)
	var cfg map[string]string
	must(t, json.Unmarshal(raw, &cfg))
	salt, err := hex.DecodeString(cfg["skippedHashSalt"])
	must(t, err)
	h := hmac.New(sha256.New, salt)
	h.Write([]byte(body))
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

func TestPurge(t *testing.T) {
	home, dir := t.TempDir(), t.TempDir()
	page := filepath.Join(dir, "budget.html")
	must(t, os.WriteFile(page, []byte("<p>token sk-ish</p>"), 0o600))
	a := openTestApp(t, home)
	m1 := manifest.New("Budget tracker", manifest.SourceUser, manifest.Provenance{Tool: "test"})
	m2 := manifest.New("Another page", manifest.SourceUser, manifest.Provenance{Tool: "test"})
	must(t, a.Create(m1, testOp))
	must(t, a.Create(m2, testOp))
	in := store.ArtifactInput{Path: page, Unconfined: true, Producer: manifest.Provenance{Tool: "test"}}
	v1, err := a.RegisterArtifact(m1.ID, in, testOp)
	must(t, err)
	_, err = a.RegisterArtifact(m2.ID, in, testOp)
	must(t, err)
	must(t, os.WriteFile(page, []byte("<p>clean</p>"), 0o600))
	_, err = a.RegisterArtifact(m1.ID, in, testOp)
	must(t, err)
	hash := v1.Hash
	hexHash := strings.TrimPrefix(hash, "sha256:")
	body := a.Store.ArtifactPath(hash)
	tmpCopy := filepath.Join(home, "tmp", hexHash[:8]+"-budget.html")
	must(t, os.MkdirAll(filepath.Dir(tmpCopy), 0o700))
	must(t, os.WriteFile(tmpCopy, []byte("<p>token sk-ish</p>"), 0o600))
	// Another body's copy that shares the 8-digit prefix is not this body's.
	otherCopy := filepath.Join(home, "tmp", hexHash[:8]+"-other.html")
	must(t, os.WriteFile(otherCopy, []byte("<p>some other page</p>"), 0o600))
	a.Close()

	out, err := runCoal(home, "no\n", "purge", hash)
	if err == nil || !strings.Contains(out, body) || !strings.Contains(out, m1.ID) || !strings.Contains(out, m2.ID) ||
		!strings.Contains(out, "versions [1]") || !strings.Contains(out, tmpCopy) {
		t.Fatalf("refusal: %v\n%s", err, out)
	}
	if _, err := os.Stat(body); err != nil {
		t.Fatal("body removed without yes")
	}

	coal(t, home, "purge", hexHash, "--yes")
	for _, p := range []string{body, tmpCopy} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("%s still exists", p)
		}
	}
	if _, err := os.Stat(otherCopy); err != nil {
		t.Errorf("an unrelated copy with the same prefix was removed: %v", err)
	}
	a = openTestApp(t, home)
	got1, err := a.Get(m1.ID) // Get validates, so the marked manifest is still valid
	must(t, err)
	art := got1.Artifacts[0]
	if art.Versions[0].Skipped != "purged" || art.Versions[1].Skipped != "" || art.Skipped != "" {
		t.Errorf("m1 artifact %+v", art)
	}
	got2, err := a.Get(m2.ID)
	must(t, err)
	if got2.Artifacts[0].Skipped != "purged" || got2.Artifacts[0].Versions[0].Skipped != "purged" {
		t.Errorf("m2 artifact %+v", got2.Artifacts[0])
	}
	if ms, _ := a.Store.List(); len(ms) != 2 {
		t.Errorf("%d manifests left", len(ms))
	}
	log, _ := os.ReadFile(filepath.Join(home, "logs", "coal.log"))
	if !strings.Contains(string(log), "purge sha256:") || strings.Contains(string(log), hexHash) {
		t.Errorf("coal.log:\n%s", log)
	}
	// The plain digest is gone from every manifest; the blind hash is the
	// HMAC of the body under the data directory's salt, and the identity
	// (uri) and the mirrored top-level hash are intact.
	blind := blindOf(t, home, "<p>token sk-ish</p>")
	for _, id := range []string{m1.ID, m2.ID} {
		raw, err := os.ReadFile(filepath.Join(home, "manifests", id+".json"))
		must(t, err)
		if strings.Contains(string(raw), hexHash) {
			t.Errorf("manifest %s still holds the plain hash", id)
		}
	}
	if art.Versions[0].Hash != blind || got2.Artifacts[0].Hash != blind || got2.Artifacts[0].Versions[0].Hash != blind {
		t.Errorf("hashes %s, %s, %s; want %s", art.Versions[0].Hash, got2.Artifacts[0].Hash, got2.Artifacts[0].Versions[0].Hash, blind)
	}
	if art.Hash != art.Versions[1].Hash || art.Versions[1].Hash == blind || art.URI != got1.Artifacts[0].URI || art.URI == "" {
		t.Errorf("m1 latest version must be untouched: %+v", art)
	}
	if s, _ := metrics.Summarize(home, time.Time{}); s.Counts[metrics.Purge] != 1 {
		t.Errorf("purge metric %v", s.Counts)
	}
	if _, err := runCoal(home, "", "purge", hash, "--yes"); err != nil {
		t.Errorf("second purge of a marked hash should be a harmless no-op: %v", err)
	}
	if _, err := runCoal(home, "", "purge", "abc", "--yes"); err == nil {
		t.Error("short hash accepted")
	}
}
