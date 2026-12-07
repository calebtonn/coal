package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/calebtonn/coal/internal/manifest"
	"github.com/calebtonn/coal/internal/store"
)

// A manifest that cannot be read might reference the hash, so purge
// refuses and deletes nothing; --force goes on and names what it missed.
func TestPurgeRefusesWithAnUnreadableManifest(t *testing.T) {
	home, dir := t.TempDir(), t.TempDir()
	page := filepath.Join(dir, "page.html")
	must(t, os.WriteFile(page, []byte("<p>body to purge</p>"), 0o600))
	a := openTestApp(t, home)
	m := manifest.New("Page", manifest.SourceUser, manifest.Provenance{Tool: "test"})
	must(t, a.Create(m, testOp))
	art, err := a.RegisterArtifact(m.ID, store.ArtifactInput{Path: page, Unconfined: true}, testOp)
	must(t, err)
	a.Close()

	// A second manifest, valid when it was written, now corrupt: it holds
	// the hash, and its text must never be echoed.
	bad := manifest.NewID()
	corrupt := `{"id": "` + bad + `", "summary": "TOPSECRETCONTENT ` + art.Hash + `"`
	must(t, os.WriteFile(filepath.Join(home, "manifests", bad+".json"), []byte(corrupt), 0o600))
	body := filepath.Join(home, "artifacts", strings.TrimPrefix(art.Hash, "sha256:"))

	out, err := runCoal(home, "", "purge", art.Hash, "--yes")
	if err == nil || !strings.Contains(err.Error(), bad+".json") || !strings.Contains(err.Error(), "nothing was deleted") {
		t.Fatalf("err %v\n%s", err, out)
	}
	if strings.Contains(out+err.Error(), "TOPSECRETCONTENT") {
		t.Errorf("manifest content echoed:\n%s\n%v", out, err)
	}
	if _, err := os.Stat(body); err != nil {
		t.Fatal("body deleted although purge refused")
	}
	b, _ := os.ReadFile(filepath.Join(home, "manifests", m.ID+".json"))
	if !strings.Contains(string(b), art.Hash) || strings.Contains(string(b), `"purged"`) {
		t.Error("manifest changed although purge refused")
	}

	out, err = runCoal(home, "", "purge", art.Hash, "--yes", "--force")
	if err != nil {
		t.Fatalf("--force: %v\n%s", err, out)
	}
	if !strings.Contains(out, "could not mark 1 unreadable") || !strings.Contains(out, bad+".json") || strings.Contains(out, "TOPSECRETCONTENT") {
		t.Errorf("--force output:\n%s", out)
	}
	if _, err := os.Stat(body); !os.IsNotExist(err) {
		t.Error("body still there after --force")
	}
	if b, _ := os.ReadFile(filepath.Join(home, "manifests", m.ID+".json")); strings.Contains(string(b), art.Hash) || !strings.Contains(string(b), `"purged"`) {
		t.Errorf("readable manifest not marked:\n%s", b)
	}
	if b, _ := os.ReadFile(filepath.Join(home, "manifests", bad+".json")); string(b) != corrupt {
		t.Error("the unreadable manifest was touched")
	}
	// A second purge finds nothing and ends cleanly.
	out, err = runCoal(home, "", "purge", art.Hash, "--yes", "--force")
	if err != nil || !strings.Contains(out, "nothing to purge") {
		t.Errorf("second purge: %v\n%s", err, out)
	}
}

func TestPurgeHelpListsWhatItKeeps(t *testing.T) {
	out, err := runCoal(t.TempDir(), "", "purge", "--help")
	must(t, err)
	for _, want := range []string{"manifest fields", "queue/failed/", "sessions/", ".git history", "outside the data directory", "--force", "salted blind", "git filter-repo"} {
		if !strings.Contains(out, want) {
			t.Errorf("help lacks %q:\n%s", want, out)
		}
	}
}

func TestCleanOpenCopies(t *testing.T) {
	home := t.TempDir()
	tmp := filepath.Join(home, "tmp")
	must(t, os.MkdirAll(filepath.Join(tmp, "summarizer-abc123"), 0o700))
	now := time.Now()
	old := now.Add(-48 * time.Hour)
	file := func(name string, mod time.Time) string {
		p := filepath.Join(tmp, name)
		must(t, os.WriteFile(p, []byte("x"), 0o600))
		must(t, os.Chtimes(p, mod, mod))
		return p
	}
	staleCopy := file("0a1b2c3d-budget.html", old)
	staleTemp := file(".open-12345", old)
	freshCopy := file("deadbeef-notes.txt", now.Add(-time.Hour))
	other := file("notes-old.txt", old)           // not coal open's naming
	upperHex := file("0A1B2C3D-report.html", old) // viewCopy writes lowercase hex only; a distinct name, because APFS folds case
	work := filepath.Join(tmp, "summarizer-abc123", "0a1b2c3d-work.txt")
	must(t, os.WriteFile(work, []byte("x"), 0o600))
	must(t, os.Chtimes(work, old, old))
	oldDir := filepath.Join(tmp, "0a1b2c3d-dir")
	must(t, os.Mkdir(oldDir, 0o700))
	must(t, os.Chtimes(oldDir, old, old))
	// A link with a matching name, pointing at a file outside tmp/.
	outside := filepath.Join(t.TempDir(), "victim.txt")
	must(t, os.WriteFile(outside, []byte("keep"), 0o600))
	link := filepath.Join(tmp, "0a1b2c3d-link.txt")
	must(t, os.Symlink(outside, link))

	if n := cleanOpenCopies(home, openCopyAge, now); n != 2 {
		t.Errorf("removed %d, want 2", n)
	}
	for _, p := range []string{staleCopy, staleTemp} {
		if _, err := os.Lstat(p); !os.IsNotExist(err) {
			t.Errorf("%s is still there", p)
		}
	}
	for _, p := range []string{freshCopy, other, upperHex, work, oldDir, outside} {
		if _, err := os.Lstat(p); err != nil {
			t.Errorf("%s was removed: %v", p, err)
		}
	}
	if _, err := os.Lstat(link); err != nil {
		t.Error("symlink removed or followed")
	}

	// tmp/ itself a symlink: nothing is touched.
	home2 := t.TempDir()
	real := t.TempDir()
	must(t, os.WriteFile(filepath.Join(real, "0a1b2c3d-x.txt"), []byte("x"), 0o600))
	must(t, os.Chtimes(filepath.Join(real, "0a1b2c3d-x.txt"), old, old))
	must(t, os.Symlink(real, filepath.Join(home2, "tmp")))
	if n := cleanOpenCopies(home2, openCopyAge, now); n != 0 {
		t.Errorf("followed a tmp symlink: removed %d", n)
	}
	if n := cleanOpenCopies(t.TempDir(), openCopyAge, now); n != 0 {
		t.Errorf("no tmp dir: %d", n)
	}
}

func TestOpenCleansStaleCopies(t *testing.T) {
	saved := opener
	opener = func(string, ...string) error { return nil }
	t.Cleanup(func() { opener = saved })
	home, dir := t.TempDir(), t.TempDir()
	page := filepath.Join(dir, "budget.html")
	must(t, os.WriteFile(page, []byte("<h1>Budget</h1>"), 0o600))
	out := coal(t, home, "add", "--intent", "Household budget tracker", "--artifact", page)
	id := strings.Fields(out)[len(strings.Fields(out))-1]
	stale := filepath.Join(home, "tmp", "0a1b2c3d-old.html")
	must(t, os.MkdirAll(filepath.Dir(stale), 0o700))
	must(t, os.WriteFile(stale, []byte("old"), 0o600))
	old := time.Now().Add(-30 * time.Hour)
	must(t, os.Chtimes(stale, old, old))
	coal(t, home, "open", id)
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Error("coal open left a stale copy")
	}
}

func TestParseAge(t *testing.T) {
	for in, want := range map[string]time.Duration{
		"30d": 30 * 24 * time.Hour, "1.5d": 36 * time.Hour, "720h": 720 * time.Hour, "90m": 90 * time.Minute, "0d": 0,
	} {
		if got, err := parseAge(in); err != nil || got != want {
			t.Errorf("%s: %v, %v", in, got, err)
		}
	}
	for _, in := range []string{"", "d", "-3d", "-1h", "soon", "30", "3w"} {
		if _, err := parseAge(in); err == nil {
			t.Errorf("%q accepted", in)
		}
	}
}

func TestQueuePruneCommand(t *testing.T) {
	home := t.TempDir()
	failed := filepath.Join(home, "queue", "failed")
	must(t, os.MkdirAll(failed, 0o700))
	put := func(name string, age time.Duration) {
		p := filepath.Join(failed, name)
		must(t, os.WriteFile(p, []byte("{}"), 0o600))
		when := time.Now().Add(-age)
		must(t, os.Chtimes(p, when, when))
	}
	put("a.json", 45*24*time.Hour)
	put("b.json", 2*24*time.Hour)
	if _, err := runCoal(home, "", "queue", "prune"); err == nil {
		t.Error("prune without --failed accepted")
	}
	out, err := runCoal(home, "", "queue", "prune", "--failed")
	if err != nil || !strings.Contains(out, "moved 1 events") {
		t.Fatalf("default 30d: %v\n%s", err, out)
	}
	out, err = runCoal(home, "", "queue", "prune", "--failed", "--older-than", "1d")
	if err != nil || !strings.Contains(out, "moved 1 events") {
		t.Fatalf("1d: %v\n%s", err, out)
	}
	if left, _ := filepath.Glob(filepath.Join(failed, "*.json")); len(left) != 0 {
		t.Errorf("left: %v", left)
	}
	if moved, _ := filepath.Glob(filepath.Join(home, "trash", "queue-failed.*.json")); len(moved) != 2 {
		t.Errorf("trash: %v", moved)
	}
	if _, err := runCoal(home, "", "queue", "prune", "--failed", "--older-than", "soon"); err == nil {
		t.Error("bad duration accepted")
	}
}
