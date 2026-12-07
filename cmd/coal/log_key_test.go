package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A key header with no footer in old history hides the key, not the rest
// of the coal log output.
func TestLogFooterlessKeyKeepsTheRest(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	home := t.TempDir()
	id := strings.TrimSpace(coal(t, home, "add", "--intent", "Household budget tracker"))
	p := filepath.Join(home, "manifests", id+".json")
	raw, err := os.ReadFile(p)
	must(t, err)
	// In the JSON file a newline inside a string is the two characters \n.
	cut := `Household budget tracker -----BEGIN PRIVATE KEY-----\nMIIEvQIBADANBgkqhkiG9w0BAQEF`
	must(t, os.WriteFile(p, []byte(strings.Replace(string(raw), "Household budget tracker", cut, 1)), 0o600))
	for _, args := range [][]string{{"-C", home, "add", "-A", "manifests"}, {"-C", home, "commit", "-q", "-m", "legacy write"}} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	out := coal(t, home, "log", "--patch", id)
	if strings.Contains(out, "MIIEvQ") || !strings.Contains(out, "[redacted: private key]") {
		t.Errorf("key not redacted:\n%s", out)
	}
	// The older commit and the rest of the patch still show.
	if !strings.Contains(out, "coal-cli: add manifest on "+id) || !strings.Contains(out, `"rev"`) {
		t.Errorf("the rest of the output is hidden:\n%s", out)
	}
}
