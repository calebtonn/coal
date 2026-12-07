package mcpserver

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func (f *fixture) proj() string { return filepath.Dir(strings.TrimPrefix(f.uri, "file://")) }

func artifactBodies(t *testing.T, f *fixture) int {
	t.Helper()
	entries, _ := os.ReadDir(filepath.Join(f.app.Store.Dir(), "artifacts"))
	return len(entries)
}

// An in-project file registers; a file outside every project directory is
// an error and is never read (#58).
func TestRegisterPathConfinement(t *testing.T) {
	f := setup(t)
	var reg RegisterOutput
	ok := filepath.Join(f.proj(), "notes.html")
	if err := os.WriteFile(ok, []byte("<p>notes</p>"), 0o600); err != nil {
		t.Fatal(err)
	}
	if res := f.call("coal_register_artifact", map[string]any{"manifestId": f.id, "path": ok}, &reg); res.IsError || reg.Artifact.Skipped != "" || reg.Artifact.Title != "notes.html" {
		t.Fatalf("in-project: %v %s %+v", res.IsError, resText(res), reg.Artifact)
	}

	home := t.TempDir()
	t.Setenv("HOME", home)
	bashrc := filepath.Join(home, ".bashrc")
	if err := os.WriteFile(bashrc, []byte("alias x=y"), 0o600); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "other.html")
	if err := os.WriteFile(outside, []byte("<p>other</p>"), 0o600); err != nil {
		t.Fatal(err)
	}
	// A sibling directory whose name starts with the project's is outside.
	sibling := f.proj() + "-copy"
	if err := os.MkdirAll(sibling, 0o700); err != nil {
		t.Fatal(err)
	}
	sib := filepath.Join(sibling, "a.html")
	if err := os.WriteFile(sib, []byte("<p>a</p>"), 0o600); err != nil {
		t.Fatal(err)
	}
	// A link inside the project to a file outside it is outside.
	link := filepath.Join(f.proj(), "link.html")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	before := artifactBodies(t, f)
	for _, p := range []string{bashrc, outside, sib, link} {
		res := f.call("coal_register_artifact", map[string]any{"manifestId": f.id, "path": p}, nil)
		if !res.IsError || !strings.Contains(resText(res), "is not inside a folder where COAL is in use; send the content inline, or ask the user to run coal add --artifact from a terminal") {
			t.Errorf("%s: %v %s", p, res.IsError, resText(res))
		}
	}
	if n := artifactBodies(t, f); n != before {
		t.Errorf("%d bodies stored, had %d", n, before)
	}
	// Inline content needs no path.
	if res := f.call("coal_register_artifact", map[string]any{"manifestId": f.id, "content": "hi", "title": "a.txt"}, &reg); res.IsError {
		t.Errorf("inline: %s", resText(res))
	}
}

// Over MCP the data dir is outside the marked folder, so it is refused
// with the same confinement error as any other outside path, including
// through a project link, and nothing is stored (#55, #58).
func TestRegisterRefusesDataDir(t *testing.T) {
	f := setup(t)
	dir := f.app.Store.Dir()
	if err := os.MkdirAll(filepath.Join(dir, "queue"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "queue", "e.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"skippedHashSalt":"x"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(f.proj(), "cfg.json")
	if err := os.Symlink(filepath.Join(dir, "config.json"), link); err != nil {
		t.Fatal(err)
	}
	before := artifactBodies(t, f)
	for _, p := range []string{filepath.Join(dir, "config.json"), filepath.Join(dir, "queue", "e.json"), link} {
		res := f.call("coal_register_artifact", map[string]any{"manifestId": f.id, "path": p}, nil)
		if !res.IsError || !strings.Contains(resText(res), "is not inside a folder where COAL is in use") {
			t.Errorf("%s: %v %s", p, res.IsError, resText(res))
		}
	}
	if n := artifactBodies(t, f); n != before {
		t.Errorf("%d bodies stored, had %d", n, before)
	}
}
