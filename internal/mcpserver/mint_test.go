package mcpserver

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The two-step mint (H1): record_intent with a chosen cwd, then register
// a file there. A cwd the caller picked authorizes nothing.
func TestRegisterTwoStepMintRefused(t *testing.T) {
	f := setup(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	docs := filepath.Join(home, "Documents")
	if err := os.MkdirAll(docs, 0o700); err != nil {
		t.Fatal(err)
	}
	tmpSub, err := os.MkdirTemp(os.TempDir(), "coal-mint-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(tmpSub) })
	cwds := []string{docs, tmpSub}
	if _, err := os.Lstat(filepath.Join(os.TempDir(), ".coal")); err != nil {
		cwds = append(cwds, os.TempDir())
	}
	before := artifactBodies(t, f)
	for _, cwd := range cwds {
		p := filepath.Join(cwd, "coal-mint-x.txt")
		if err := os.WriteFile(p, []byte("private"), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Remove(p) })
		var rec RecordOutput
		if res := f.call("coal_record_intent", map[string]any{"summary": "mint", "cwd": cwd}, &rec); res.IsError {
			t.Fatalf("record: %s", resText(res))
		}
		res := f.call("coal_register_artifact", map[string]any{"manifestId": rec.ID, "path": p}, nil)
		if !res.IsError || !strings.Contains(resText(res), "is not inside a folder where COAL is in use") {
			t.Errorf("%s: %v %s", cwd, res.IsError, resText(res))
		}
		// A planted marker naming a record this store does not hold counts for nothing.
		if cwd != os.TempDir() {
			planted := `{"$schema":"x","manifest":"01890000-0000-7000-8000-000000000001"}`
			if err := os.WriteFile(filepath.Join(cwd, ".coal"), []byte(planted), 0o600); err != nil {
				t.Fatal(err)
			}
			res = f.call("coal_register_artifact", map[string]any{"manifestId": rec.ID, "path": p}, nil)
			if !res.IsError {
				t.Errorf("%s: planted marker accepted: %s", cwd, resText(res))
			}
		}
	}
	if n := artifactBodies(t, f); n != before {
		t.Errorf("%d bodies stored, had %d", n, before)
	}
}

// A marker COAL knows makes a project: a context in a subfolder works and
// a missing file is a clean error.
func TestRegisterMarkedProject(t *testing.T) {
	f := setup(t)
	sub := filepath.Join(f.proj(), "src")
	if err := os.MkdirAll(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(sub, "app.html")
	if err := os.WriteFile(p, []byte("<p>app</p>"), 0o600); err != nil {
		t.Fatal(err)
	}
	var rec RecordOutput
	f.call("coal_record_intent", map[string]any{"summary": "sub work", "cwd": sub}, &rec)
	// The new record has no marker of its own: its context is below the
	// project's marker, which names the original record, and that record
	// has a path context in the marked folder, so the folder counts as
	// one where COAL is in use.
	var reg RegisterOutput
	if res := f.call("coal_register_artifact", map[string]any{"manifestId": rec.ID, "path": p}, &reg); res.IsError || reg.Artifact.Skipped != "" {
		t.Fatalf("subdir context: %v %s", res.IsError, resText(res))
	}
	res := f.call("coal_register_artifact", map[string]any{"manifestId": f.id, "path": filepath.Join(f.proj(), "nope.html")}, nil)
	if !res.IsError || !strings.Contains(resText(res), "does not exist") {
		t.Errorf("missing: %v %s", res.IsError, resText(res))
	}
}
