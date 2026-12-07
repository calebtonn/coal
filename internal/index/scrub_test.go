package index

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
)

func TestScrubSkipsLinksAndZeroesPlainFiles(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "victim.txt")
	must(t, os.WriteFile(outside, []byte("keep me"), 0o600))
	link := filepath.Join(dir, "index.db-journal")
	must(t, os.Symlink(outside, link))
	if r := Scrub(link); r == "" {
		t.Error("a symlink should be skipped with a reason")
	}
	hard := filepath.Join(dir, "index.db-wal")
	must(t, os.Link(outside, hard))
	if r := Scrub(hard); r == "" {
		t.Error("a hard-linked file should be skipped with a reason")
	}
	if b, _ := os.ReadFile(outside); string(b) != "keep me" {
		t.Errorf("outside file changed: %q", b)
	}
	if r := Scrub(filepath.Join(dir, "missing")); r != "" {
		t.Errorf("a missing file is not a skip: %q", r)
	}
	if r := Scrub(dir); r == "" {
		t.Error("a directory should be skipped")
	}
	plain := filepath.Join(dir, "plain")
	must(t, os.WriteFile(plain, []byte("secret text"), 0o600))
	if r := Scrub(plain); r != "" {
		t.Fatalf("plain file: %q", r)
	}
	b, _ := os.ReadFile(plain)
	if len(b) != len("secret text") || string(b) != string(make([]byte, len(b))) {
		t.Errorf("not zeroed: %q", b)
	}
}

func TestOpenDoesNotChmodThroughSymlinks(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "victim.txt")
	must(t, os.WriteFile(outside, []byte("keep"), 0o644))
	must(t, os.Chmod(outside, 0o644))
	must(t, os.Symlink(outside, filepath.Join(dir, "index.db-journal")))
	ix, err := Open(filepath.Join(dir, "index.db"))
	must(t, err)
	ix.Close()
	if st, _ := os.Stat(outside); st.Mode().Perm() != 0o644 {
		t.Errorf("outside mode %v", st.Mode().Perm())
	}
}

func TestNeedsUpgrade(t *testing.T) {
	dir := t.TempDir()
	if n, err := NeedsUpgrade(filepath.Join(dir, "none.db")); n || err != nil {
		t.Errorf("missing: %v %v", n, err)
	}
	cur := filepath.Join(dir, "cur.db")
	ix, err := Open(cur)
	must(t, err)
	must(t, ix.Close())
	if n, err := NeedsUpgrade(cur); n || err != nil {
		t.Errorf("current: %v %v", n, err)
	}
	nometa := filepath.Join(dir, "nometa.db")
	db, err := sql.Open("sqlite", "file:"+nometa)
	must(t, err)
	_, err = db.Exec(`CREATE TABLE other(x)`)
	must(t, err)
	db.Close()
	if n, err := NeedsUpgrade(nometa); !n || err != nil {
		t.Errorf("no meta: %v %v", n, err)
	}
	old := filepath.Join(dir, "old.db")
	db, err = sql.Open("sqlite", "file:"+old)
	must(t, err)
	_, err = db.Exec(`CREATE TABLE meta(key TEXT PRIMARY KEY, value TEXT)`)
	must(t, err)
	_, err = db.Exec(`INSERT INTO meta VALUES('schema','2')`)
	must(t, err)
	db.Close()
	if n, err := NeedsUpgrade(old); !n || err != nil {
		t.Errorf("old: %v %v", n, err)
	}
	// Locked: an error, not an upgrade.
	defer func(v int) { upgradeBusyMS = v }(upgradeBusyMS)
	upgradeBusyMS = 100
	db, err = sql.Open("sqlite", "file:"+cur)
	must(t, err)
	defer db.Close()
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`PRAGMA journal_mode=DELETE`)
	must(t, err)
	_, err = db.Exec(`BEGIN EXCLUSIVE`)
	must(t, err)
	if n, err := NeedsUpgrade(cur); n || err == nil {
		t.Errorf("locked: %v %v", n, err)
	}
}
