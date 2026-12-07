package app

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/calebtonn/coal/internal/manifest"
	"github.com/calebtonn/coal/internal/store"
)

// writeOldIndex makes a schema 2 index.db at path, closed cleanly.
func writeOldIndex(t *testing.T, path string) {
	t.Helper()
	old, err := sql.Open("sqlite", "file:"+path)
	must(t, err)
	for _, q := range []string{
		`CREATE TABLE meta(key TEXT PRIMARY KEY, value TEXT)`,
		`INSERT INTO meta VALUES('schema','2')`,
	} {
		_, err := old.Exec(q)
		must(t, err)
	}
	must(t, old.Close())
}

// A symlinked or hard-linked sidecar of an old index must not make the
// upgrade write to the file it points at.
func TestUpgradeNeverZeroesFilesOutsideTheDataDir(t *testing.T) {
	home := t.TempDir()
	outside := filepath.Join(t.TempDir(), "victim.txt")
	const content = "do not touch this file"
	must(t, os.WriteFile(outside, []byte(content), 0o600))
	s, err := store.Open(home, store.WithHistory(false))
	must(t, err)
	ipath := filepath.Join(s.Dir(), "index.db")
	writeOldIndex(t, ipath)
	must(t, os.Symlink(outside, ipath+"-journal"))
	must(t, os.Symlink(outside, ipath+"-wal"))
	hard := filepath.Join(t.TempDir(), "hard.txt")
	must(t, os.WriteFile(hard, []byte(content), 0o600))
	must(t, os.Link(hard, ipath+"-shm"))

	a, err := Open(home, store.WithHistory(false))
	if err == nil {
		a.Close()
	}
	for _, p := range []string{outside, hard} {
		if b, _ := os.ReadFile(p); string(b) != content {
			t.Errorf("%s was changed: %q", p, b)
		}
	}
}

// A current index that cannot be read right now (a writer holds the lock
// longer than the busy timeout) is not an upgrade: nothing is rebuilt,
// zeroed or set aside.
func TestLockedCurrentIndexIsNotZeroed(t *testing.T) {
	home := t.TempDir()
	s, err := store.Open(home, store.WithHistory(false))
	must(t, err)
	m := manifest.New("Household budget tracker", manifest.SourceUser, manifest.Provenance{Tool: "test"})
	must(t, s.Create(m, op))
	ipath := filepath.Join(s.Dir(), "index.db")
	a, err := Open(home, store.WithHistory(false))
	must(t, err)
	must(t, a.Index.Checkpoint())
	must(t, a.Close())
	// Rollback-journal mode, so an exclusive lock blocks readers too.
	db, err := sql.Open("sqlite", "file:"+ipath)
	must(t, err)
	defer db.Close()
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`PRAGMA journal_mode=DELETE`)
	must(t, err)
	before, err := os.ReadFile(ipath)
	must(t, err)
	_, err = db.Exec(`BEGIN EXCLUSIVE`)
	must(t, err)

	if err := upgradeIndex(s, ipath); err == nil {
		t.Error("upgradeIndex should report the busy index")
	}
	after, err := os.ReadFile(ipath)
	must(t, err)
	if string(before) != string(after) {
		t.Error("the live index file changed")
	}
	if left, _ := filepath.Glob(ipath + ".rebuild-*"); len(left) != 0 {
		t.Errorf("rebuild files made: %v", left)
	}
	if left, _ := filepath.Glob(ipath + ".broken.*"); len(left) != 0 {
		t.Errorf("index set aside: %v", left)
	}
}

// A rebuild file a crashed upgrade left is zeroed and removed on open; a
// symlink with that name is left alone.
func TestOpenCleansLeftoverRebuildFiles(t *testing.T) {
	home := t.TempDir()
	s, err := store.Open(home, store.WithHistory(false))
	must(t, err)
	ipath := filepath.Join(s.Dir(), "index.db")
	must(t, os.WriteFile(ipath+".rebuild-aaaaaaaaaaaa", []byte("old text"), 0o600))
	must(t, os.WriteFile(ipath+".rebuild-aaaaaaaaaaaa-wal", []byte("old text"), 0o600))
	// Not COAL's names: kept.
	must(t, os.WriteFile(ipath+".rebuild-notes", []byte("my notes"), 0o600))
	outside := filepath.Join(t.TempDir(), "victim.txt")
	must(t, os.WriteFile(outside, []byte("keep"), 0o600))
	must(t, os.Symlink(outside, ipath+".rebuild-bbbbbbbbbbbb"))

	a, err := Open(home, store.WithHistory(false))
	must(t, err)
	defer a.Close()
	left, _ := filepath.Glob(ipath + ".rebuild-*")
	if len(left) != 2 || left[0] != ipath+".rebuild-bbbbbbbbbbbb" || left[1] != ipath+".rebuild-notes" {
		t.Errorf("left: %v", left)
	}
	if b, _ := os.ReadFile(ipath + ".rebuild-notes"); string(b) != "my notes" {
		t.Errorf("unrelated file changed: %q", b)
	}
	if b, _ := os.ReadFile(outside); string(b) != "keep" {
		t.Errorf("outside file changed: %q", b)
	}
}
