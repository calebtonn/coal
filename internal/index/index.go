// Package index keeps a SQLite FTS5 index of Intent Manifests. It is
// derived data: Rebuild recreates it from manifests alone.
package index

import (
	"database/sql"
	"errors"
	"fmt"
	"html"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"modernc.org/sqlite" // also registers the "sqlite" driver

	"github.com/calebtonn/coal/internal/manifest"
)

// schemaVersion changes whenever the tables below change. Open never
// migrates a file at another version in place: it returns ErrNeedsUpgrade
// and leaves the file alone, since the index is derived and is rebuilt into
// a new file.
//
// Version 3 is the first whose rows were all built from redacted
// manifests (ADR-023). An index at an older version may hold credentials,
// so the app does not migrate it in place: it builds a new file and
// renames it over the old one (see NeedsUpgrade and the app package).
const schemaVersion = "3"

const schema = `
CREATE TABLE IF NOT EXISTS meta(key TEXT PRIMARY KEY, value TEXT);
CREATE TABLE IF NOT EXISTS docs(
	id TEXT PRIMARY KEY, summary TEXT, source TEXT, status TEXT,
	last_activity_at TEXT, updated_at TEXT, artifact_count INTEGER, next_step TEXT, rev INTEGER);
CREATE VIRTUAL TABLE IF NOT EXISTS fts USING fts5(
	id UNINDEXED, summary, goal, tags, artifacts, next_step, state_summary,
	tokenize='porter unicode61');
`

// Index is an open index.db. It is safe for concurrent use, and several
// processes may open the same file: WAL and a busy timeout cover that.
type Index struct {
	db *sql.DB
}

// ErrNeedsUpgrade is returned by Open for an existing index that was written
// at another schema version, or that has no schema row. Open leaves such a
// file untouched: dropping its tables would leave the old text in free pages.
var ErrNeedsUpgrade = errors.New("the search index was written by an older version of COAL and must be rebuilt from your manifests; run `coal reindex`, or start any coal command and COAL sets it aside and rebuilds it")

// isOldIndex reports whether path is a non-empty database that is not at
// the current schema version. A missing or empty file is not. A file that is
// not a database (IsCorrupt) is not either: Open reports that itself. Any
// other probe error is returned. It never writes.
func isOldIndex(path string) (bool, error) {
	st, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	if st.Mode().IsRegular() && st.Size() == 0 {
		return false, nil
	}
	need, err := NeedsUpgrade(path)
	if err != nil || !need {
		return false, err
	}
	// No meta table or row: old only if the file holds some other table.
	var v string
	if err := probe(path, `SELECT value FROM meta WHERE key = 'schema'`, &v); err == nil {
		return true, nil // a version was read and differs
	}
	var n int
	if err := probe(path, `SELECT count(*) FROM sqlite_master`, &n); err != nil {
		if IsCorrupt(err) {
			return false, nil
		}
		return false, err
	}
	return n > 0, nil
}

// Open opens or creates the index at path. An existing index at another
// schema version is not migrated: Open returns ErrNeedsUpgrade and the file
// is not changed.
func Open(path string) (*Index, error) {
	if old, err := isOldIndex(path); err != nil {
		return nil, fmt.Errorf("open index %s: %w", path, err)
	} else if old {
		return nil, fmt.Errorf("open index %s: %w", path, ErrNeedsUpgrade)
	}
	// The index holds manifest text: create it 0600 (SQLite gives its -wal
	// and -shm files the same mode) and tighten an older, wider one.
	// A symlink or a hard-linked file is never chmodded: it may belong to
	// something outside the data dir.
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		if f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600); err == nil {
			f.Close()
		}
	}
	for _, sfx := range append([]string{""}, Sidecars...) {
		chmod600(path + sfx)
	}
	q := url.Values{}
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "synchronous(NORMAL)")
	// Deleted rows are overwritten with zeros, so a removed or replaced
	// row does not linger in a free page.
	q.Add("_pragma", "secure_delete(ON)")
	q.Set("_txlock", "immediate")
	db, err := sql.Open("sqlite", "file:"+path+"?"+q.Encode())
	if err != nil {
		return nil, err
	}
	ix := &Index{db: db}
	if err := ix.migrate(); err != nil {
		db.Close()
		return nil, fmt.Errorf("open index %s: %w", path, err)
	}
	for _, sfx := range append([]string{""}, Sidecars...) {
		chmod600(path + sfx)
	}
	return ix, nil
}

func (ix *Index) migrate() error {
	tx, err := ix.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var v string
	err = tx.QueryRow(`SELECT value FROM meta WHERE key = 'schema'`).Scan(&v)
	if err != nil && !errors.Is(err, sql.ErrNoRows) && !strings.Contains(err.Error(), "no such table") {
		return err
	}
	if v != schemaVersion {
		// Nothing is dropped. A version that differs, or tables with no
		// schema row, is an old index (another process may have made it
		// since Open looked); only an empty database is initialized.
		var n int
		if err := tx.QueryRow(`SELECT count(*) FROM sqlite_master`).Scan(&n); err != nil {
			return err
		}
		if v != "" || n > 0 {
			return ErrNeedsUpgrade
		}
	}
	if _, err := tx.Exec(schema); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT OR REPLACE INTO meta(key, value) VALUES('schema', ?)`, schemaVersion); err != nil {
		return err
	}
	return tx.Commit()
}

// upgradeBusyMS is the busy timeout of the NeedsUpgrade probe. A variable
// so a test can shorten it.
var upgradeBusyMS = 5000

// NeedsUpgrade reports whether the index at path exists and was written at
// a schema version other than the current one. It is true only when a
// schema version was read and differs, or when the meta table or its schema
// row is missing. A file that is missing or not a database at all
// (IsCorrupt) is not an upgrade: Open creates or sets it aside as before.
// Any other error, such as a busy or locked database, a permission error or
// SQLITE_CANTOPEN, is returned with false: the caller must not rebuild or
// zero anything on it.
func NeedsUpgrade(path string) (bool, error) {
	if _, err := os.Lstat(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	var v string
	err := probe(path, `SELECT value FROM meta WHERE key = 'schema'`, &v)
	switch {
	case err == nil:
		return v != schemaVersion, nil
	case errors.Is(err, sql.ErrNoRows), strings.Contains(err.Error(), "no such table: meta"):
		return true, nil // an index from before versions
	case IsCorrupt(err):
		return false, nil
	default:
		return false, err
	}
}

// probeOnce runs a one-row query on a fresh connection with the given mode.
func probeOnce(path, mode, query string, dest ...any) error {
	db, err := sql.Open("sqlite", fmt.Sprintf("file:%s?mode=%s&_pragma=busy_timeout(%d)", path, mode, upgradeBusyMS))
	if err != nil {
		return err
	}
	defer db.Close()
	return db.QueryRow(query).Scan(dest...)
}

// probe runs a one-row query on a read-only connection. SQLite cannot roll
// back a hot journal on a read-only connection (SQLITE_READONLY_ROLLBACK,
// 776), so for that error alone, and only when the file and its sidecars are
// plain single-link files, it retries read-write, without changing the
// journal mode, so SQLite can finish the rollback. A symlink, a hard link or
// any other error is returned and nothing is written.
func probe(path, query string, dest ...any) error {
	err := probeOnce(path, "ro", query, dest...)
	var se *sqlite.Error
	if !errors.As(err, &se) || se.Code() != 776 {
		return err
	}
	for _, sfx := range append([]string{""}, Sidecars...) {
		lst, lerr := os.Lstat(path + sfx)
		if errors.Is(lerr, os.ErrNotExist) {
			continue
		}
		sys, ok := lst.Sys().(*syscall.Stat_t)
		if lerr != nil || !lst.Mode().IsRegular() || !ok || uint64(sys.Nlink) != 1 {
			return err
		}
	}
	if rerr := probeOnce(path, "rw", query, dest...); rerr != nil {
		return rerr
	}
	return nil
}

// OpenNew creates a new index file at path with mode 0600, which SQLite
// copies to the -wal and -shm files it makes, and opens it. The path must
// not exist.
func OpenNew(path string) (*Index, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, err
	}
	f.Close()
	return Open(path)
}

// Checkpoint folds the write-ahead log into the main file and empties it.
func (ix *Index) Checkpoint() error {
	_, err := ix.db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`)
	return err
}

// Sidecars are the files SQLite keeps next to an index file. They belong
// to that file and are removed with it.
var Sidecars = []string{"-wal", "-shm", "-journal"}

// openRegular opens path with O_NOFOLLOW after checking that it is a
// regular file with one link, and that the opened file is the one checked.
// A missing file returns (nil, ""). Anything else that is unsafe returns
// (nil, reason).
func openRegular(path string, flag int) (*os.File, string) {
	lst, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ""
	}
	if err != nil {
		return nil, fmt.Sprintf("%s: %v", path, err)
	}
	if !lst.Mode().IsRegular() {
		return nil, path + ": not a regular file"
	}
	if sys, ok := lst.Sys().(*syscall.Stat_t); !ok || uint64(sys.Nlink) != 1 {
		return nil, path + ": more than one hard link"
	}
	f, err := os.OpenFile(path, flag|syscall.O_NOFOLLOW, 0)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ""
		}
		return nil, fmt.Sprintf("%s: %v", path, err)
	}
	fst, err := f.Stat()
	if err != nil || !os.SameFile(lst, fst) {
		f.Close()
		return nil, path + ": changed while opening"
	}
	return f, ""
}

func chmod600(path string) {
	if f, _ := openRegular(path, os.O_RDONLY); f != nil {
		f.Chmod(0o600)
		f.Close()
	}
}

// Scrub overwrites the file at path with zeros, in place and best effort,
// so the bytes of a replaced index do not stay in a file another process
// still has open or in blocks the filesystem keeps. It does not remove the
// file. It never follows a symlink and never writes to a file with more
// than one hard link or to anything that is not a regular file: such a
// path is skipped and the reason returned, for the caller to log. A missing
// file, or a scrub that worked, returns "".
func Scrub(path string) (skipped string) {
	f, reason := openRegular(path, os.O_WRONLY)
	if f == nil {
		return reason
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return path + ": " + err.Error()
	}
	zero := make([]byte, 64<<10)
	for off := int64(0); off < st.Size(); off += int64(len(zero)) {
		n := min(int64(len(zero)), st.Size()-off)
		if _, err := f.WriteAt(zero[:n], off); err != nil {
			return path + ": " + err.Error()
		}
	}
	f.Sync()
	return ""
}

var rebuildName = regexp.MustCompile(`^\.rebuild-[0-9a-f]{12}(?:-wal|-shm|-journal)?$`)

// RebuildFiles lists the scratch files of an index upgrade next to path:
// path + ".rebuild-" + 12 lower-case hex digits, optionally followed by one
// SQLite sidecar suffix. Any other name, such as index.db.rebuild-notes, is
// not COAL's and is never listed.
func RebuildFiles(path string) []string {
	names, _ := filepath.Glob(path + ".rebuild-*")
	var out []string
	for _, n := range names {
		if rebuildName.MatchString(strings.TrimPrefix(n, path)) {
			out = append(out, n)
		}
	}
	return out
}

// CleanRebuilds scrubs and removes the index.db.rebuild-* files, and their
// sidecars, that a crashed upgrade left next to the index at path. They are
// COAL's own scratch files. Only regular single-link files are touched; a
// symlink or hard-linked file is skipped and its reason returned. It returns
// the number of files removed. The caller must hold the exclusive index
// lock, so a running upgrade's file is not taken.
func CleanRebuilds(path string) (removed int, skipped []string) {
	for _, n := range RebuildFiles(path) {
		if r := Scrub(n); r != "" {
			skipped = append(skipped, r)
			continue
		}
		if err := os.Remove(n); err == nil {
			removed++
		} else if !errors.Is(err, os.ErrNotExist) {
			skipped = append(skipped, fmt.Sprintf("%s: %v", n, err))
		}
	}
	return removed, skipped
}

// IsCorrupt reports whether err from Open means the file is not a usable
// database (SQLITE_CORRUPT or SQLITE_NOTADB), as opposed to a busy or
// permission error that a retry or the user should handle.
func IsCorrupt(err error) bool {
	var se *sqlite.Error
	if !errors.As(err, &se) {
		return false
	}
	code := se.Code() & 0xff // primary code without the extended bits
	return code == 11 || code == 26
}

// Stamp returns the time stamp used in index.db.broken.<stamp> names.
func Stamp() string { return time.Now().UTC().Format("20060102T150405Z") }

// MoveAside renames path+sfx to <path>.broken.<stamp><sfx>, adding -N before
// sfx when that name exists, so nothing is overwritten. The file keeps its
// content, and a symlink is moved as a link, never followed. After the move
// SQLite no longer sees it as a sidecar of path. It returns the new name.
func MoveAside(path, sfx, stamp string) (string, error) {
	dst := path + ".broken." + stamp + sfx
	for n := 1; ; n++ {
		if _, err := os.Lstat(dst); errors.Is(err, os.ErrNotExist) {
			break
		}
		dst = fmt.Sprintf("%s.broken.%s-%d%s", path, stamp, n, sfx)
		if n > 1000 {
			return "", fmt.Errorf("no free name for %s", path+sfx)
		}
	}
	if err := os.Rename(path+sfx, dst); err != nil {
		return "", err
	}
	return dst, nil
}

// SetAside overwrites path and its -wal, -shm and -journal files with zeros
// (see Scrub) and renames them to <name>.broken.<stamp>, so a fresh index can
// be created in its place. Nothing is deleted. It returns the new names. A
// symlink or hard-linked file cannot be zeroed (that would change the other
// link's content); it is still renamed, so no old sidecar stays next to the
// new index.db. SetAsideReport also returns the moved files that were not
// zeroed.
func SetAside(path string) ([]string, error) {
	moved, _, err := SetAsideReport(path)
	return moved, err
}

// SetAsideReport is SetAside that also returns the moved names that were not
// zeroed and may still hold old text.
func SetAsideReport(path string) (moved, unzeroed []string, err error) {
	stamp := Stamp()
	for _, sfx := range append([]string{""}, Sidecars...) {
		skipped := Scrub(path + sfx)
		if _, serr := os.Lstat(path + sfx); serr != nil {
			continue
		}
		dst, err := MoveAside(path, sfx, stamp)
		if errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return moved, unzeroed, err
		}
		moved = append(moved, dst)
		if skipped != "" {
			unzeroed = append(unzeroed, dst)
		}
	}
	return moved, unzeroed, nil
}

// Close closes the database.
func (ix *Index) Close() error { return ix.db.Close() }

// Count returns the number of indexed manifests.
func (ix *Index) Count() (int, error) {
	var n int
	err := ix.db.QueryRow(`SELECT count(*) FROM docs`).Scan(&n)
	return n, err
}

// IDs returns every indexed manifest id in sorted order.
func (ix *Index) IDs() ([]string, error) {
	rows, err := ix.db.Query(`SELECT id FROM docs ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// Upsert adds or replaces one manifest. It does nothing when the index
// already holds a higher rev that is not older by updatedAt, so a slow
// writer cannot replace a newer row.
func (ix *Index) Upsert(m *manifest.Manifest) error {
	tx, err := ix.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := upsert(tx, m); err != nil {
		return err
	}
	return tx.Commit()
}

// Delete removes one manifest. Deleting an id that is not there is not an error.
func (ix *Index) Delete(id string) error {
	tx, err := ix.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := remove(tx, id); err != nil {
		return err
	}
	return tx.Commit()
}

// Rebuild clears the index and adds ms, in one transaction.
func (ix *Index) Rebuild(ms []*manifest.Manifest) error {
	tx, err := ix.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM docs; DELETE FROM fts;`); err != nil {
		return err
	}
	for _, m := range ms {
		if err := upsert(tx, m); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func remove(tx *sql.Tx, id string) error {
	if _, err := tx.Exec(`DELETE FROM fts WHERE rowid IN (SELECT rowid FROM docs WHERE id = ?)`, id); err != nil {
		return err
	}
	_, err := tx.Exec(`DELETE FROM docs WHERE id = ?`, id)
	return err
}

func upsert(tx *sql.Tx, m *manifest.Manifest) error {
	// Ignore only an older write: a lower rev that is also not newer by
	// updatedAt. A git revert or a hand-restored file can carry a lower rev
	// with a newer updatedAt, and must replace the row.
	var rev int
	var updated string
	err := tx.QueryRow(`SELECT coalesce(rev, 0), coalesce(updated_at, '') FROM docs WHERE id = ?`, m.ID).Scan(&rev, &updated)
	if err == nil && rev > m.Rev && updated >= utcSeconds(m.UpdatedAt) {
		return nil
	} else if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err := remove(tx, m.ID); err != nil {
		return err
	}
	source := m.Intent.Source
	if source == "" {
		source = manifest.SourceModel // the schema default
	}
	res, err := tx.Exec(`INSERT INTO docs(id, summary, source, status, last_activity_at, updated_at, artifact_count, next_step, rev)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		m.ID, m.Intent.Summary, source, m.Status, utcSeconds(m.State.LastActivityAt), utcSeconds(m.UpdatedAt),
		len(m.Artifacts), m.State.NextStep, m.Rev)
	if err != nil {
		return err
	}
	rowid, err := res.LastInsertId()
	if err != nil {
		return err
	}
	var titles []string
	for _, a := range m.Artifacts {
		if a.Title != "" {
			titles = append(titles, a.Title)
		}
	}
	_, err = tx.Exec(`INSERT INTO fts(rowid, id, summary, goal, tags, artifacts, next_step, state_summary)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?)`, rowid, m.ID,
		clean(m.Intent.Summary), clean(m.Intent.Goal), clean(strings.Join(m.Intent.Tags, " ")),
		clean(strings.Join(titles, "\n")), clean(m.State.NextStep), clean(m.State.Summary))
	return err
}

// utcSeconds normalises an RFC 3339 timestamp to UTC with second
// precision, so ORDER BY on the text sorts by time. Unparseable values
// are kept as they are.
func utcSeconds(ts string) string {
	t, err := time.Parse(time.RFC3339Nano, ts)
	if err != nil {
		return ts
	}
	return t.UTC().Format(time.RFC3339)
}

// Snippet markers. They are private-use characters, stripped from indexed
// text by clean, so after HTML-escaping a snippet they are the only places
// <b> and </b> can come from.
const (
	markOpen  = "\ue000"
	markClose = "\ue001"
)

var cleaner = strings.NewReplacer(markOpen, "", markClose, "")

func clean(s string) string { return cleaner.Replace(s) }

var unmark = strings.NewReplacer(markOpen, "<b>", markClose, "</b>")

// safeSnippet HTML-escapes FTS5 snippet output and turns the markers into
// <b> and </b>, so <b> is the only markup in the result.
func safeSnippet(s string) string { return unmark.Replace(html.EscapeString(s)) }
