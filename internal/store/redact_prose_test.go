package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/calebtonn/coal/internal/manifest"
)

// Prose that uses the words password and login must not grow a marker on
// each save, because the store redacts on read and on write.
func TestProseSurvivesRepeatedUpdates(t *testing.T) {
	s, m := setup(t)
	next := "Fix the login page so the password reset works"
	for i := 0; i < 4; i++ {
		_, err := s.Update(m.ID, 0, func(m *manifest.Manifest) error {
			m.State.NextStep = next
			m.State.Summary = "Work " + string(rune('a'+i)) + " on the token and secret key docs"
			return nil
		}, Op{})
		must(t, err)
	}
	got, err := s.Get(m.ID)
	must(t, err)
	if got.State.NextStep != next || strings.Contains(got.State.NextStep, "redacted") {
		t.Errorf("nextStep %q", got.State.NextStep)
	}
	raw, _ := os.ReadFile(filepath.Join(s.Dir(), "manifests", m.ID+".json"))
	if strings.Contains(string(raw), "redacted") {
		t.Errorf("manifest on disk:\n%s", raw)
	}
	// A real redaction does not grow either.
	line := "machine h login me password hunter2-secret"
	for i := 0; i < 3; i++ {
		_, err := s.Update(m.ID, 0, func(m *manifest.Manifest) error { m.State.NextStep = line; return nil }, Op{})
		must(t, err)
		_, err = s.Update(m.ID, 0, func(m *manifest.Manifest) error { return nil }, Op{})
		if err != nil && err != ErrNoChange {
			t.Fatal(err)
		}
	}
	got, _ = s.Get(m.ID)
	if got.State.NextStep != "machine h login me password [redacted: netrc password]" {
		t.Errorf("nextStep %q", got.State.NextStep)
	}
}

// Two tags that redact to the same marker leave one tag, and the written
// manifest still validates.
func TestTagsCollidingAfterRedaction(t *testing.T) {
	s, _ := setup(t)
	m := manifest.New("tags", manifest.SourceUser, manifest.Provenance{Tool: "test"})
	m.Intent.Tags = []string{"sk-ant-api03-abcdefghijklmnopqrstuvwxyz0123", "sk-ant-api03-zyxwvutsrqponmlkjihgfedcba9876", "plain"}
	must(t, s.Create(m, Op{}))
	raw, err := os.ReadFile(filepath.Join(s.Dir(), "manifests", m.ID+".json"))
	must(t, err)
	must(t, manifest.Validate(raw))
	got, err := s.Get(m.ID)
	must(t, err)
	if len(got.Intent.Tags) != 2 || got.Intent.Tags[0] != "[redacted: sk- key]" || got.Intent.Tags[1] != "plain" {
		t.Errorf("tags %v", got.Intent.Tags)
	}
	// Different rules give different markers, so those tags both stay.
	m2 := manifest.New("tags", manifest.SourceUser, manifest.Provenance{Tool: "test"})
	m2.Intent.Tags = []string{"sk-ant-api03-abcdefghijklmnopqrstuvwxyz0123", "ghp_" + strings.Repeat("b", 36)}
	must(t, s.Create(m2, Op{}))
	got, _ = s.Get(m2.ID)
	if len(got.Intent.Tags) != 2 {
		t.Errorf("tags %v", got.Intent.Tags)
	}
}

// A save that redacts logs the manifest id and the rule names, never the
// matched text. A read that redacts logs nothing.
func TestRedactionLogged(t *testing.T) {
	s, _ := setup(t)
	logp := filepath.Join(s.Dir(), "logs", "coal.log")
	key := "sk-ant-api03-abcdefghijklmnopqrstuvwxyz0123"
	gh := "ghp_" + strings.Repeat("q", 36)
	m := manifest.New("key "+key, manifest.SourceUser, manifest.Provenance{Tool: "test"})
	m.State.NextStep = "use " + gh
	must(t, s.Create(m, Op{}))
	raw, err := os.ReadFile(logp)
	must(t, err)
	log := string(raw)
	if !strings.Contains(log, "redacted manifest "+m.ID+": GitHub token, sk- key") {
		t.Errorf("log:\n%s", log)
	}
	if strings.Contains(log, key) || strings.Contains(log, gh) || strings.Contains(log, "abcdefghijkl") || strings.Contains(log, "qqqqqq") {
		t.Errorf("log holds a secret:\n%s", log)
	}
	// A legacy file read redacts but does not log.
	before := len(raw)
	p := filepath.Join(s.Dir(), "manifests", m.ID+".json")
	disk, _ := os.ReadFile(p)
	must(t, os.WriteFile(p, []byte(strings.Replace(string(disk), "[redacted: sk- key]", key, 1)), 0o600))
	if _, err := s.Get(m.ID); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(logp); len(raw) != before {
		t.Errorf("a read logged:\n%s", raw)
	}
}

func TestExemptNamesS1(t *testing.T) {
	s, m := setup(t)
	dir := t.TempDir()
	for _, name := range []string{"tokenizer.py", "tokenizer_config.json", "tokens.css", "design-tokens.json", "my_design_tokens.json", "secret-santa.md"} {
		if got := register(t, s, m.ID, dir, name, "harmless text"); got != "" {
			t.Errorf("%s: skipped %q", name, got)
		}
	}
	for _, name := range []string{"my-secret.md", "api_token.py", "access-tokens.md", "tokenizer-secret.txt", "design-tokens-secret.json", "tokens.css.key"} {
		if got := register(t, s, m.ID, dir, name, "harmless text"); !strings.Contains(got, "file name matches") {
			t.Errorf("%s: skipped %q", name, got)
		}
	}
	// The body is still scanned.
	if got := register(t, s, m.ID, dir, "tokenizer.js", `password = "hunter2hunter2"`); !strings.Contains(got, "possible secret") {
		t.Errorf("tokenizer.js body: %q", got)
	}
}
