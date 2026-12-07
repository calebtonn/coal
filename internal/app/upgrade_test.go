package app

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/calebtonn/coal/internal/manifest"
	"github.com/calebtonn/coal/internal/store"
)

// An index.db written by a binary before redaction holds the secret. Open
// builds a new file from the redacted manifests, renames it over the old
// one and removes the old sidecars.
func TestOpenUpgradesOldIndexIntoANewFile(t *testing.T) {
	const secret = "sk-ant-api03-abcdefghijklmnopqrstuvwxyz0123"
	home := t.TempDir()
	// A legacy manifest on disk, written by the old binary with the key.
	s, err := store.Open(home, store.WithHistory(false))
	must(t, err)
	m := manifest.New("Household budget tracker", manifest.SourceUser, manifest.Provenance{Tool: "test"})
	must(t, s.Create(m, op))
	p := filepath.Join(home, "manifests", m.ID+".json")
	raw, err := os.ReadFile(p)
	must(t, err)
	must(t, os.WriteFile(p, []byte(strings.Replace(string(raw), "Household budget tracker", "Household budget tracker using key "+secret, 1)), 0o600))

	// The old index: schema 2, the secret in docs and fts, WAL mode, left
	// open the way a running old process would.
	ipath := filepath.Join(home, "index.db")
	old, err := sql.Open("sqlite", "file:"+ipath+"?_pragma=journal_mode(WAL)")
	must(t, err)
	defer old.Close()
	old.SetMaxOpenConns(1)
	text := "Household budget tracker using key " + secret
	for _, q := range []string{
		`CREATE TABLE meta(key TEXT PRIMARY KEY, value TEXT)`,
		`CREATE TABLE docs(id TEXT PRIMARY KEY, summary TEXT, source TEXT, status TEXT, last_activity_at TEXT, updated_at TEXT, artifact_count INTEGER, next_step TEXT, rev INTEGER)`,
		`CREATE VIRTUAL TABLE fts USING fts5(id UNINDEXED, summary, goal, tags, artifacts, next_step, state_summary, tokenize='porter unicode61')`,
		`INSERT INTO meta VALUES('schema','2')`,
		`INSERT INTO docs(rowid, id, summary, source, status, last_activity_at, updated_at, artifact_count, next_step, rev) VALUES(1, '` + m.ID + `', '` + text + `', 'user', 'active', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z', 0, '', 1)`,
		`INSERT INTO fts(rowid, id, summary) VALUES(1, '` + m.ID + `', '` + text + `')`,
	} {
		_, err := old.Exec(q)
		must(t, err)
	}
	oldWal, err := os.Stat(ipath + "-wal")
	must(t, err)
	if b, _ := os.ReadFile(ipath + "-wal"); !strings.Contains(string(b), "abcdefghijklmnop") {
		t.Fatal("the old WAL should hold the secret for this test to mean anything")
	}
	must(t, os.Chmod(ipath, 0o644))

	a, err := Open(home, store.WithHistory(false))
	must(t, err)
	defer a.Close()

	for _, q := range []string{"abcdefghijklmnopqrstuvwxyz0123", "sk-ant", "budget"} {
		for _, r := range find(t, a, q) {
			if strings.Contains(r.Summary, "abcdefghijklmnop") {
				t.Errorf("search %q returned the secret: %q", q, r.Summary)
			}
		}
	}
	if rs := find(t, a, "budget"); len(rs) != 1 || !strings.Contains(rs[0].Summary, "[redacted: sk- key]") {
		t.Errorf("search budget: %+v", rs)
	}
	must(t, a.Index.Checkpoint())
	for _, sfx := range []string{"", "-wal", "-shm", "-journal"} {
		b, err := os.ReadFile(ipath + sfx)
		if err != nil {
			continue
		}
		if strings.Contains(string(b), "abcdefghijklmnop") || strings.Contains(string(b), "sk-ant-api03") {
			t.Errorf("index.db%s holds the secret", sfx)
		}
		if st, _ := os.Stat(ipath + sfx); st.Mode().Perm() != 0o600 {
			t.Errorf("index.db%s mode %v, want 0600", sfx, st.Mode().Perm())
		}
	}
	// Whatever -wal is there now is the new file's, not the old one's.
	if st, err := os.Stat(ipath + "-wal"); err == nil && os.SameFile(st, oldWal) {
		t.Error("the old -wal file is still in place")
	}
	if left, _ := filepath.Glob(ipath + ".rebuild-*"); len(left) != 0 {
		t.Errorf("rebuild files left: %v", left)
	}
}
