package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/calebtonn/coal/internal/manifest"
)

func TestDeniedNamesSEC10(t *testing.T) {
	s, m := setup(t)
	dir := t.TempDir()
	for _, name := range []string{"terraform.tfvars", "prod.tfvars", "state.tfstate", "state.tfstate.backup", "my-secret.md", "Secrets.txt",
		"api_token.py", "access-tokens.md", ".bash_history", ".zsh_history", ".python_history", "kubeconfig", "work.ovpn", "AuthKey.p8",
		"backup.gpg", "pub.asc", "service-account-prod.json", "service-account.json", "wifi.mobileconfig"} {
		if got := register(t, s, m.ID, dir, name, "harmless text"); !strings.Contains(got, "file name matches") {
			t.Errorf("%s: skipped %q", name, got)
		}
	}
	for _, name := range []string{"variables.tf", "main.tfstate.md", "history.md", "kubeconfig-guide.md", "ovpn-notes.txt", "p8.md",
		"gpg-howto.md", "asc.md", "service.json", "service-accounts.md", "mobile.md", "budget.html"} {
		if got := register(t, s, m.ID, dir, name, "harmless text"); got != "" {
			t.Errorf("%s: skipped %q", name, got)
		}
	}
}

func TestSensitiveDirsSEC10(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	s, m := setup(t)
	for _, d := range []string{".config/git", ".config/op", ".azure", ".config/gcloud", ".terraform.d", ".npm/_logs"} {
		if got := register(t, s, m.ID, filepath.Join(home, d), "data.txt", "x"); got != "sensitive location: ~/"+d {
			t.Errorf("~/%s: %q", d, got)
		}
	}
	for _, d := range []string{".config/other", ".npm/cache", ".azure-notes", ".config/gitui"} {
		if got := register(t, s, m.ID, filepath.Join(home, d), "data.txt", "x"); got != "" {
			t.Errorf("~/%s: skipped %q", d, got)
		}
	}
}

// The verified examples from the issue are skipped with the rule named.
func TestVerifiedBodiesSEC10(t *testing.T) {
	s, m := setup(t)
	dir := t.TempDir()
	for body, rule := range map[string]string{
		"sk_live_4eC39HqLyjWDarjtT1zdp7dc":              "Stripe key",
		"key = AIzaSyA-1b2C3d4E5f6G7h8I9j0K1l2M3n4O5pQ": "Google API key",
		"ASIAIOSFODNN7EXAMPLE":                          "AWS temporary key",
		`password = "hunter2hunter2"`:                   "generic secret",
	} {
		if got := register(t, s, m.ID, dir, "cfg-"+rule[:3]+".py", body); got != "possible secret: "+rule {
			t.Errorf("%q: skipped %q", body, got)
		}
	}
	// Ordinary web and Python code is stored.
	for name, body := range map[string]string{
		"app.ts":    "const token = getToken()\nconst password = form.password.value",
		"a.html":    `<input type="password" placeholder="Enter your password"><style>.token{color:red}</style>`,
		"notes.md":  "The token bucket limits rate. Set password = \"${DB_PASSWORD}\" in env.",
		"conf.py":   `password = os.environ["DB_PASSWORD"]` + "\n" + `api_key = "your-api-key-here"`,
		"x_test.py": `password = "hunter2hunter2"`,
	} {
		if got := register(t, s, m.ID, dir, name, body); got != "" {
			t.Errorf("%s: skipped %q", name, got)
		}
	}
}

func TestWriteRedactsEveryProseField(t *testing.T) {
	s, _ := setup(t)
	key := "sk-ant-api03-abcdefghijklmnopqrstuvwxyz0123"
	gh := "ghp_" + strings.Repeat("q", 36)
	m := manifest.New("Build a budget tracker with my key "+key+" in HTML", manifest.SourceUser, manifest.Provenance{Tool: "test"})
	m.Intent.Goal = "use " + gh
	m.Intent.Tags = []string{"a " + key, "a " + gh, "plain"}
	m.State.Summary = "key is " + key
	m.State.NextStep = "rotate " + gh
	m.State.OpenQuestions = []string{"is " + key + " live?"}
	m.Contexts = []manifest.Context{{Kind: "path", Key: "/tmp/x", Label: "x " + key}}
	must(t, s.Create(m, Op{}))
	raw, err := os.ReadFile(filepath.Join(s.Dir(), "manifests", m.ID+".json"))
	must(t, err)
	if strings.Contains(string(raw), key) || strings.Contains(string(raw), gh) || !strings.Contains(string(raw), "[redacted: sk- key]") {
		t.Fatalf("manifest on disk:\n%s", raw)
	}
	got, err := s.Get(m.ID)
	must(t, err)
	if got.Intent.Summary != "Build a budget tracker with my key [redacted: sk- key] in HTML" || got.Intent.Source != manifest.SourceUser {
		t.Errorf("summary %q", got.Intent.Summary)
	}
	if len(got.Intent.Tags) != 3 || got.Intent.Tags[2] != "plain" {
		t.Errorf("tags %v", got.Intent.Tags)
	}
	if got.ID != m.ID || got.Contexts[0].Key != "/tmp/x" || got.Provenance.Tool != "test" {
		t.Errorf("identifiers changed: %+v", got)
	}
}

func TestRedactedSummaryStaysValid(t *testing.T) {
	s, _ := setup(t)
	// The marker is longer than a bare Stripe key's prefix run, and the
	// summary sits at the schema's limit.
	long := strings.Repeat("word ", 38) + "sk_live_4eC39HqLyjWDarjtT1zdp7dc tail words"
	m := manifest.New(long, manifest.SourceUser, manifest.Provenance{Tool: "test"})
	must(t, s.Create(m, Op{}))
	got, err := s.Get(m.ID)
	must(t, err)
	if n := len([]rune(got.Intent.Summary)); n > 200 || strings.Contains(got.Intent.Summary, "sk_live") {
		t.Errorf("%d runes: %q", n, got.Intent.Summary)
	}
	if strings.Contains(got.Intent.Summary, "[redacted") && !strings.Contains(got.Intent.Summary, "[redacted: Stripe key]") {
		t.Errorf("cut marker: %q", got.Intent.Summary)
	}
}

// A manifest written before the fix is redacted on read, and the file is
// rewritten clean only by the next normal write.
func TestLegacyManifestRedactedOnRead(t *testing.T) {
	s, _ := setup(t)
	key := "sk-ant-api03-abcdefghijklmnopqrstuvwxyz0123"
	m := manifest.New("legacy", manifest.SourceUser, manifest.Provenance{Tool: "test"})
	must(t, s.Create(m, Op{}))
	p := filepath.Join(s.Dir(), "manifests", m.ID+".json")
	raw, _ := os.ReadFile(p)
	legacy := strings.Replace(string(raw), `"summary": "legacy"`, `"summary": "legacy `+key+`"`, 1)
	must(t, os.WriteFile(p, []byte(legacy), 0o600))

	got, err := s.Get(m.ID)
	must(t, err)
	if strings.Contains(got.Intent.Summary, key) || !strings.Contains(got.Intent.Summary, "[redacted: sk- key]") {
		t.Errorf("read: %q", got.Intent.Summary)
	}
	ms, _ := s.List()
	for _, x := range ms {
		if strings.Contains(x.Intent.Summary, key) {
			t.Errorf("list: %+v", x)
		}
	}
	if disk, _ := os.ReadFile(p); !strings.Contains(string(disk), key) {
		t.Error("a read must not rewrite the file")
	}
	_, err = s.Update(m.ID, 0, func(m *manifest.Manifest) error { m.Status = manifest.StatusPaused; return nil }, Op{})
	must(t, err)
	if disk, _ := os.ReadFile(p); strings.Contains(string(disk), key) {
		t.Error("the next write left the secret in the file")
	}
}

func TestWriteSessionRedacts(t *testing.T) {
	s, _ := setup(t)
	type scratch struct {
		FirstPrompt string   `json:"firstPrompt"`
		Notes       []string `json:"notes"`
		ManifestID  string   `json:"manifestID"`
	}
	key := "AKIAABCDEFGHIJKLMNOP"
	v := scratch{FirstPrompt: "use " + key, Notes: []string{key}, ManifestID: "0192-abc"}
	must(t, s.WriteSession("claude-code:session:x", &v))
	b, err := os.ReadFile(s.SessionPath("claude-code:session:x"))
	must(t, err)
	if strings.Contains(string(b), key) || !strings.Contains(string(b), "[redacted: AWS access key]") || !strings.Contains(string(b), "0192-abc") {
		t.Errorf("session file:\n%s", b)
	}
}
