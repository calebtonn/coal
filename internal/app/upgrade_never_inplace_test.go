package app

import (
	"bytes"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/calebtonn/coal/internal/index"
	"github.com/calebtonn/coal/internal/manifest"
	"github.com/calebtonn/coal/internal/store"
)

// writeOldIndexWithSecret makes a schema 2 index.db holding secret in docs
// and fts, closed cleanly.
func writeOldIndexWithSecret(t *testing.T, path, id, secret string) {
	t.Helper()
	text := "Household budget tracker using key " + secret
	writeOldIndexStmts(t, path,
		`CREATE TABLE meta(key TEXT PRIMARY KEY, value TEXT)`,
		`CREATE TABLE docs(id TEXT PRIMARY KEY, summary TEXT, source TEXT, status TEXT, last_activity_at TEXT, updated_at TEXT, artifact_count INTEGER, next_step TEXT, rev INTEGER)`,
		`CREATE VIRTUAL TABLE fts USING fts5(id UNINDEXED, summary, goal, tags, artifacts, next_step, state_summary, tokenize='porter unicode61')`,
		`INSERT INTO meta VALUES('schema','2')`,
		`INSERT INTO docs(rowid, id, summary, source, status, last_activity_at, updated_at, artifact_count, next_step, rev) VALUES(1, '`+id+`', '`+text+`', 'user', 'active', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z', 0, '', 1)`,
		`INSERT INTO fts(rowid, id, summary) VALUES(1, '`+id+`', '`+text+`')`,
	)
}

func writeOldIndexStmts(t *testing.T, path string, stmts ...string) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+path)
	must(t, err)
	for _, q := range stmts {
		_, err := db.Exec(q)
		must(t, err)
	}
	must(t, db.Close())
}

// secretManifest creates a manifest in a new data dir whose file on disk
// carries the secret, as an old binary would have written it.
func secretManifest(t *testing.T, home, secret string) (*store.Store, *manifest.Manifest) {
	t.Helper()
	s, err := store.Open(home, store.WithHistory(false))
	must(t, err)
	m := manifest.New("Household budget tracker", manifest.SourceUser, manifest.Provenance{Tool: "test"})
	must(t, s.Create(m, op))
	p := filepath.Join(home, "manifests", m.ID+".json")
	raw, err := os.ReadFile(p)
	must(t, err)
	must(t, os.WriteFile(p, []byte(strings.Replace(string(raw), "Household budget tracker", "Household budget tracker using key "+secret, 1)), 0o600))
	return s, m
}

func noSecret(t *testing.T, ipath, frag string) {
	t.Helper()
	files, _ := filepath.Glob(ipath + "*")
	for _, f := range files {
		if b, err := os.ReadFile(f); err == nil && bytes.Contains(b, []byte(frag)) {
			t.Errorf("%s holds the old secret", f)
		}
	}
}

func TestOpenOldIndexNeverServesOrKeepsSecret(t *testing.T) {
	secret := "sk-ant-api03-" + "abcdefghijklmnopqrstuvwxyz0123"
	home := t.TempDir()
	_, m := secretManifest(t, home, secret)
	ipath := filepath.Join(home, "index.db")
	writeOldIndexWithSecret(t, ipath, m.ID, secret)
	must(t, os.Chmod(ipath, 0o644))

	a, err := Open(home, store.WithHistory(false))
	must(t, err)
	defer a.Close()
	for _, q := range []string{"abcdefghijklmnopqrstuvwxyz0123", "budget"} {
		for _, r := range find(t, a, q) {
			if strings.Contains(r.Summary, "abcdefghijklmnop") {
				t.Errorf("search %q returned the secret: %q", q, r.Summary)
			}
		}
	}
	if rs := find(t, a, "budget"); len(rs) != 1 {
		t.Errorf("results come from rebuilt manifests: %+v", rs)
	}
	must(t, a.Index.Checkpoint())
	noSecret(t, ipath, "abcdefghijklmnop")
	if st, _ := os.Stat(ipath); st.Mode().Perm() != 0o600 {
		t.Errorf("index.db mode %v", st.Mode().Perm())
	}
	if need, err := index.NeedsUpgrade(ipath); need || err != nil {
		t.Errorf("schema not current: %v %v", need, err)
	}
}

// When the upgrade cannot finish, the old index is zeroed and set aside and
// a fresh one is built from manifests.
func TestSetAsideOldZeroesBrokenFiles(t *testing.T) {
	secret := "sk-ant-api03-" + "abcdefghijklmnopqrstuvwxyz0123"
	home := t.TempDir()
	s, m := secretManifest(t, home, secret)
	ipath := filepath.Join(home, "index.db")
	writeOldIndexWithSecret(t, ipath, m.ID, secret)
	must(t, setAsideOld(s, ipath, errors.New("forced")))
	broken, _ := filepath.Glob(ipath + ".broken.*")
	if len(broken) == 0 {
		t.Fatal("no index.db.broken.* file")
	}
	noSecret(t, ipath, "abcdefghijklmnop")
	if _, err := os.Lstat(ipath); err == nil {
		t.Error("index.db still in place")
	}
	a, err := Open(home, store.WithHistory(false))
	must(t, err)
	defer a.Close()
	if rs := find(t, a, "budget"); len(rs) != 1 {
		t.Errorf("fresh index: %+v", rs)
	}
}

// A corrupt index and its sidecars are zeroed before they are set aside, and
// links are never followed.
func TestCorruptIndexIsZeroedAndLinksUntouched(t *testing.T) {
	home := t.TempDir()
	s, err := store.Open(home, store.WithHistory(false))
	must(t, err)
	ipath := filepath.Join(s.Dir(), "index.db")
	// Not a database, but it carries text that must not survive.
	must(t, os.WriteFile(ipath, []byte("garbage garbage garbage OLDSECRETTEXT garbage garbage garbage garbage"), 0o600))
	const content = "do not touch this file"
	outside := filepath.Join(t.TempDir(), "victim.txt")
	must(t, os.WriteFile(outside, []byte(content), 0o600))
	hard := filepath.Join(t.TempDir(), "hard.txt")
	must(t, os.WriteFile(hard, []byte(content), 0o600))
	must(t, os.Link(hard, ipath+"-shm"))

	a, err := Open(home, store.WithHistory(false))
	if err == nil {
		a.Close()
	}
	for _, p := range []string{outside, hard} {
		if b, err := os.ReadFile(p); err != nil || string(b) != content {
			t.Errorf("%s was changed or removed: %q %v", p, b, err)
		}
	}
	broken, _ := filepath.Glob(ipath + ".broken.*")
	if len(broken) == 0 {
		t.Fatalf("no index.db.broken.* file (Open: %v)", err)
	}
	noSecret(t, ipath, "OLDSECRETTEXT")
	for _, b := range broken {
		if data, _ := os.ReadFile(b); bytes.Contains(data, []byte("garbage")) {
			t.Errorf("%s holds old text", b)
		}
	}
}

// After the rename, a linked sidecar of the replaced index is neither
// followed nor removed through.
func TestUpgradeKeepsLinkedSidecarTargets(t *testing.T) {
	secret := "sk-ant-api03-" + "abcdefghijklmnopqrstuvwxyz0123"
	home := t.TempDir()
	_, m := secretManifest(t, home, secret)
	ipath := filepath.Join(home, "index.db")
	writeOldIndexWithSecret(t, ipath, m.ID, secret)
	const content = "do not touch this file"
	outside := filepath.Join(t.TempDir(), "victim.txt")
	must(t, os.WriteFile(outside, []byte(content), 0o600))
	hard := filepath.Join(t.TempDir(), "hard.txt")
	must(t, os.WriteFile(hard, []byte(content), 0o600))
	must(t, os.Symlink(outside, ipath+"-journal"))
	must(t, os.Link(hard, ipath+"-shm"))

	a, err := Open(home, store.WithHistory(false))
	if err == nil {
		a.Close()
	}
	for _, p := range []string{outside, hard} {
		if b, err := os.ReadFile(p); err != nil || string(b) != content {
			t.Errorf("%s was changed or removed: %q %v", p, b, err)
		}
	}
}

// An old index with a stray -journal makes SQLite's read-only probe fail with
// SQLITE_READONLY_ROLLBACK. It is still upgraded, and no old text survives.
func TestOldIndexWithStrayJournalIsRebuilt(t *testing.T) {
	validHeader := append([]byte{0xd9, 0xd5, 0x05, 0xf9, 0x20, 0xa1, 0x63, 0xd7}, make([]byte, 504)...)
	for name, j := range map[string][]byte{"short": []byte("0123456789"), "header": validHeader} {
		t.Run(name, func(t *testing.T) {
			secret := "sk-ant-api03-" + "abcdefghijklmnopqrstuvwxyz0123"
			home := t.TempDir()
			_, m := secretManifest(t, home, secret)
			ipath := filepath.Join(home, "index.db")
			writeOldIndexWithSecret(t, ipath, m.ID, secret)
			must(t, os.WriteFile(ipath+"-journal", j, 0o600))

			a, err := Open(home, store.WithHistory(false))
			must(t, err)
			defer a.Close()
			if rs := find(t, a, "budget"); len(rs) != 1 {
				t.Errorf("rebuilt index: %+v", rs)
			}
			must(t, a.Index.Checkpoint())
			noSecret(t, ipath, "abcdefghijklmnop")
			if need, err := index.NeedsUpgrade(ipath); need || err != nil {
				t.Errorf("schema not current: %v %v", need, err)
			}
		})
	}
}

// A symlinked or hard-linked -journal is never written through, and the
// failure names the file and the way out.
func TestOldIndexWithLinkedJournalIsNotWritten(t *testing.T) {
	for _, kind := range []string{"symlink", "hardlink"} {
		t.Run(kind, func(t *testing.T) {
			secret := "sk-ant-api03-" + "abcdefghijklmnopqrstuvwxyz0123"
			home := t.TempDir()
			_, m := secretManifest(t, home, secret)
			ipath := filepath.Join(home, "index.db")
			writeOldIndexWithSecret(t, ipath, m.ID, secret)
			const content = "0123456789"
			target := filepath.Join(t.TempDir(), "victim")
			must(t, os.WriteFile(target, []byte(content), 0o600))
			if kind == "symlink" {
				must(t, os.Symlink(target, ipath+"-journal"))
			} else {
				must(t, os.Link(target, ipath+"-journal"))
			}
			a, err := Open(home, store.WithHistory(false))
			if err == nil {
				a.Close()
			} else if !strings.Contains(err.Error(), "coal reindex") || !strings.Contains(err.Error(), ipath) {
				t.Errorf("unclear error: %v", err)
			}
			if b, err := os.ReadFile(target); err != nil || string(b) != content {
				t.Errorf("target changed: %q %v", b, err)
			}
		})
	}
}

// A symlink sidecar of the replaced index is removed; its target is not.
func TestUpgradeRemovesSymlinkSidecar(t *testing.T) {
	secret := "sk-ant-api03-" + "abcdefghijklmnopqrstuvwxyz0123"
	home := t.TempDir()
	_, m := secretManifest(t, home, secret)
	ipath := filepath.Join(home, "index.db")
	writeOldIndexWithSecret(t, ipath, m.ID, secret)
	const content = "do not touch this file"
	target := filepath.Join(t.TempDir(), "victim.txt")
	must(t, os.WriteFile(target, []byte(content), 0o600))
	must(t, os.Symlink(target, ipath+"-shm"))
	a, err := Open(home, store.WithHistory(false))
	must(t, err)
	defer a.Close()
	if _, err := os.Lstat(ipath + "-shm"); err == nil {
		if st, _ := os.Lstat(ipath + "-shm"); st.Mode()&os.ModeSymlink != 0 {
			t.Error("symlink sidecar still in place")
		}
	}
	if b, err := os.ReadFile(target); err != nil || string(b) != content {
		t.Errorf("target changed: %q %v", b, err)
	}
}
