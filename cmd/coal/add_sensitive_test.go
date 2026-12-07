package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// coal add --artifact never reads the COAL data dir (#55), but a normal
// file anywhere is registered: the person at the keyboard chose it (#58).
func TestAddArtifactSensitiveAndOutside(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	home := t.TempDir()
	must(t, os.WriteFile(filepath.Join(home, "config.json"), []byte(`{"skippedHashSalt":"x"}`), 0o600))
	page := filepath.Join(t.TempDir(), "notes.md")
	must(t, os.WriteFile(page, []byte("# Notes"), 0o600))

	out, err := runCoal(home, "", "add", "--intent", "Budget", "--artifact", filepath.Join(home, "config.json"))
	must(t, err)
	if !strings.Contains(out, "body not copied (sensitive location: COAL data dir)") {
		t.Errorf("config.json: %s", out)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	id := lines[len(lines)-1]
	a := openTestApp(t, home)
	m, err := a.Get(id)
	must(t, err)
	if len(m.Artifacts) != 1 || m.Artifacts[0].Skipped == "" || m.Artifacts[0].Size != nil {
		t.Errorf("artifacts: %+v", m.Artifacts)
	}
	if entries, _ := os.ReadDir(filepath.Join(home, "artifacts")); len(entries) != 0 {
		t.Errorf("%d bodies stored", len(entries))
	}

	out, err = runCoal(home, "", "add", "--intent", "Notes", "--artifact", page)
	must(t, err)
	if strings.Contains(out, "not copied") {
		t.Errorf("outside file: %s", out)
	}
	if entries, _ := os.ReadDir(filepath.Join(home, "artifacts")); len(entries) != 1 {
		t.Errorf("%d bodies stored, want 1", len(entries))
	}
}

// coal add --artifact is not confined, so a sensitive path, directly or
// through a link, is still recorded as a skipped entry with the sensitive
// note, and no body is stored (#55).
func TestAddArtifactSensitiveStillSkipped(t *testing.T) {
	userHome := t.TempDir()
	t.Setenv("HOME", userHome)
	must(t, os.MkdirAll(filepath.Join(userHome, ".ssh"), 0o700))
	ssh := filepath.Join(userHome, ".ssh", "config")
	must(t, os.WriteFile(ssh, []byte("Host private"), 0o600))
	data := t.TempDir()
	link := filepath.Join(t.TempDir(), "notes.txt")
	must(t, os.Symlink(ssh, link))

	for _, p := range []string{ssh, link} {
		out, err := runCoal(data, "", "add", "--intent", "Keys", "--artifact", p)
		must(t, err)
		if !strings.Contains(out, "body not copied (sensitive location: ~/.ssh)") {
			t.Errorf("%s: %s", p, out)
		}
		lines := strings.Split(strings.TrimSpace(out), "\n")
		a := openTestApp(t, data)
		m, err := a.Get(lines[len(lines)-1])
		must(t, err)
		if len(m.Artifacts) != 1 || m.Artifacts[0].Skipped != "sensitive location: ~/.ssh" || m.Artifacts[0].Size != nil {
			t.Errorf("%s: artifacts %+v", p, m.Artifacts)
		}
	}
	if entries, _ := os.ReadDir(filepath.Join(data, "artifacts")); len(entries) != 0 {
		t.Errorf("%d bodies stored", len(entries))
	}
}
