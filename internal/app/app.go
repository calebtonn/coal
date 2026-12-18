// Package app ties the store and the search index together. Every writer
// (CLI, daemon, MCP server, capture) goes through it so the index follows
// the store. The manifest files are the truth: an index error after a
// successful store write is logged, not returned, and coal reindex repairs it.
package app

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"

	"modernc.org/sqlite"

	"github.com/calebtonn/coal/internal/index"
	"github.com/calebtonn/coal/internal/manifest"
	"github.com/calebtonn/coal/internal/store"
)

// App is an open data directory: the store and its index.db.
type App struct {
	Store *store.Store
	Index *index.Index
}

// Open opens the store at home and its index. Pass
// store.WithDeferredHistory() from hooks, so no write runs git. An empty index is rebuilt
// from manifests/, so a new or deleted index.db never hides manifests. A
// corrupt index.db is renamed to index.db.broken.<ts> and replaced.
func Open(home string, opts ...store.Option) (*App, error) {
	s, err := store.Open(home, opts...)
	if err != nil {
		return nil, err
	}
	// Non-hook callers commit what hooks left pending (ADR-014). A
	// failure is logged: the writes are safe on disk and the next flush
	// retries.
	if !s.Deferred() {
		if _, err := s.CommitPending("", 0); err != nil {
			s.Log("history: committing pending writes: %v", err)
		}
	}
	path := filepath.Join(s.Dir(), "index.db")
	if err := upgradeIndex(s, path); err != nil {
		// Do not fall back to migrating the old index in place: dropping its
		// rows leaves the old text in the file's free pages. Set it aside
		// (renamed, not deleted) and let a fresh index be built below.
		s.Log("index: upgrade failed: %v", err)
		if err := setAsideOld(s, path, err); err != nil {
			return nil, err
		}
	}
	cleanRebuilds(s, path)
	ix, err := index.Open(path)
	if errors.Is(err, index.ErrNeedsUpgrade) {
		if err := setAsideOld(s, path, err); err != nil {
			return nil, err
		}
		ix, err = index.Open(path)
	} else if err != nil && index.IsCorrupt(err) {
		ix, err = setAsideCorrupt(s, path, err)
	}
	if err != nil {
		return nil, indexOpenError(path, err)
	}
	a := &App{Store: s, Index: ix}
	if err := a.rebuildIfEmpty(); err != nil {
		ix.Close()
		return nil, err
	}
	return a, nil
}

// setAsideCorrupt replaces a corrupt index under the exclusive index lock
// (#77). It opens the index again first: another process may have
// replaced it while this one waited for the lock. The file and its
// sidecars may hold old text, so they are zeroed, then set aside
// (SetAside zeroes again; a symlink or hard link is never written
// through).
func setAsideCorrupt(s *store.Store, path string, cause error) (*index.Index, error) {
	unlock, err := (&App{Store: s}).indexLock(true)
	if err != nil {
		return nil, err
	}
	defer unlock()
	ix, err := index.Open(path)
	if err == nil || !index.IsCorrupt(err) {
		return ix, err
	}
	scrubFiles(s, path, true)
	moved, unzeroed, merr := index.SetAsideReport(path)
	if merr != nil {
		return nil, errors.Join(cause, merr)
	}
	s.Log("index: %v; moved %v aside and starting a fresh index", cause, moved)
	if len(unzeroed) > 0 {
		s.Log("index: %v could not be zeroed (a link to another file) and may still hold old text", unzeroed)
	}
	return index.Open(path)
}

// SQLite primary result codes that indexOpenError tells apart.
const (
	sqlitePerm     = 3
	sqliteBusy     = 5
	sqliteLocked   = 6
	sqliteReadOnly = 8
	sqliteFull     = 13
	sqliteCantOpen = 14

	sqliteReadOnlyRollback = 776
)

// indexOpenError turns an index error into a message the user can act on
// (#77). coal reindex opens the index too, so it cannot help when the
// index will not open; the generic message says to move the files by
// hand, after which any coal command builds a fresh index.
func indexOpenError(path string, err error) error {
	code, full := -1, -1
	var se *sqlite.Error
	if errors.As(err, &se) {
		code, full = se.Code()&0xff, se.Code()
	}
	dir := filepath.Dir(path)
	switch {
	case code == sqliteBusy || code == sqliteLocked:
		return fmt.Errorf("the search index %s is in use by another process; try again in a moment: %w", path, err)
	case code == sqliteFull || errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT):
		return fmt.Errorf("the disk that holds %s is full. Free some space and run coal again; nothing was lost: %w", path, err)
	// 776, READONLY_ROLLBACK: a leftover journal COAL will not roll back
	// because it is a link; that is the generic case below.
	case code == sqliteReadOnly && full != sqliteReadOnlyRollback || errors.Is(err, syscall.EROFS):
		return fmt.Errorf("the search index %s cannot be written: the file or the disk is read-only. Make %s writable by you (mode 0600, folder %s mode 0700) and run coal again: %w", path, filepath.Base(path), dir, err)
	case code == sqlitePerm || errors.Is(err, fs.ErrPermission) || code == sqliteCantOpen && noAccess(path, dir):
		return fmt.Errorf("permission denied on the search index %s. It and its folder %s must belong to you (file mode 0600, folder 0700); fix that and run coal again: %w", path, dir, err)
	}
	return fmt.Errorf("the search index %s could not be checked or opened. Move %s and its -wal, -shm and -journal files out of %s by hand (into trash/ is fine), then run `coal reindex` or any other coal command: it builds a new index from manifests/, and nothing is lost: %w", path, filepath.Base(path), dir, err)
}

// noAccess reports whether the current user cannot read and write the
// index file, when it exists, or create files in its folder. SQLite's
// "unable to open" error does not say which.
func noAccess(path, dir string) bool {
	const rOK, wOK = 4, 2
	if _, err := os.Lstat(path); err == nil && syscall.Access(path, rOK|wOK) != nil {
		return true
	}
	return syscall.Access(dir, wOK) != nil
}

// setAsideOld zeroes and sets aside an index that is confirmed to be at
// another schema version, so a fresh one is built from manifests/. A probe
// error (busy, locked, permission) touches nothing and returns nil: the
// caller's next index.Open reports the problem.
func setAsideOld(s *store.Store, path string, cause error) error {
	// Under the exclusive index lock, so two processes never set the same
	// file aside at once (#77). The check below repeats under the lock.
	unlock, err := (&App{Store: s}).indexLock(true)
	if err != nil {
		return err
	}
	defer unlock()
	need, nerr := index.NeedsUpgrade(path)
	if nerr != nil {
		s.Log("index: not touching %s: %v", path, nerr)
		return nil
	}
	if !need {
		return nil
	}
	scrubFiles(s, path, true)
	moved, unzeroed, merr := index.SetAsideReport(path)
	if merr != nil {
		return fmt.Errorf("the old search index %s could not be set aside (%v); move it away and run coal again: %w", path, merr, cause)
	}
	s.Log("index: the old search index was set aside as %v and is being rebuilt from your manifests; nothing is lost, and the set-aside files can be deleted", moved)
	if len(unzeroed) > 0 {
		s.Log("index: %v could not be zeroed (a link to another file) and may still hold old text", unzeroed)
	}
	return nil
}

// upgradeIndex replaces an index.db written at an older schema version.
// Before ADR-023 the index held manifest text unredacted, and SQLite does
// not erase dropped pages, so the old file is not reused. Under the
// exclusive index lock it builds a new file (index.db.rebuild-<rand>, mode
// 0600) from Store.List, which redacts on read; closes it with its log
// folded in; zeroes the old file and its -wal, -shm and -journal files;
// renames the new file over index.db; and removes the old sidecars, which
// belong to the old file.
//
// The lock holds back every COAL process that writes through the app. A
// process that already had the old index open keeps its handle on the
// replaced file: it may serve its old rows and its writes are lost until
// it restarts or the next reindex. Zeroing the old file makes such a
// process fail with a database error instead of serving the old text.
func upgradeIndex(s *store.Store, path string) error {
	if need, err := index.NeedsUpgrade(path); err != nil || !need {
		return err
	}
	a := &App{Store: s}
	unlock, err := a.indexLock(true)
	if err != nil {
		return err
	}
	defer unlock()
	if need, err := index.NeedsUpgrade(path); err != nil || !need { // another process upgraded it
		return err
	}
	var rnd [6]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return err
	}
	tmp := path + ".rebuild-" + hex.EncodeToString(rnd[:])
	cleanup := func() {
		for _, sfx := range append([]string{""}, index.Sidecars...) {
			os.Remove(tmp + sfx)
		}
	}
	nx, err := index.OpenNew(tmp)
	if err != nil {
		cleanup()
		return err
	}
	ms, errs := s.List()
	for _, e := range errs {
		s.Log("reindex: skipped: %v", e)
	}
	err = nx.Rebuild(ms)
	if err == nil {
		err = nx.Checkpoint()
	}
	if cerr := nx.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		cleanup()
		return err
	}
	// Close removes the new file's own -wal and -shm; make sure.
	for _, sfx := range index.Sidecars {
		os.Remove(tmp + sfx)
	}
	scrubFiles(s, path, true)
	if err := os.Rename(tmp, path); err != nil {
		cleanup()
		return err
	}
	// These sidecars belong to the replaced file and must not stay next to
	// the new one, or SQLite would replay them into it. Remove a symlink
	// itself, zero and remove a plain single-link file, and move anything
	// else (a hard link) away from the index.db name without writing to it.
	stamp := index.Stamp()
	for _, sfx := range index.Sidecars {
		p := path + sfx
		st, err := os.Lstat(p)
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				s.Log("index: not removing %s: %v", p, err)
			}
			continue
		}
		if st.Mode()&os.ModeSymlink != 0 {
			// Removes the link, never its target.
			if err := os.Remove(p); err != nil {
				s.Log("index: not removing %s: %v", p, err)
			}
			continue
		}
		sys, ok := st.Sys().(*syscall.Stat_t)
		if !st.Mode().IsRegular() || !ok || uint64(sys.Nlink) != 1 {
			dst, err := index.MoveAside(path, sfx, stamp)
			if err != nil {
				s.Log("index: could not move %s away (%v); it may hold old text and SQLite may use it with the new index. Move it aside yourself", p, err)
			} else {
				s.Log("index: %s is not a plain single-link file (a hard link?). It was moved to %s and was not zeroed; it may still hold old text", p, dst)
			}
			continue
		}
		if r := index.Scrub(p); r != "" {
			s.Log("index: not removing %s", r)
			continue
		}
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			s.Log("index: not removing %s: %v", p, err)
		}
	}
	s.Log("index: rebuilt into a new file for schema upgrade: %d manifests", len(ms))
	return nil
}

// scrubFiles zeroes the index file (when main is set) and its sidecars. A
// path that is not a plain single-link file is skipped and logged.
func scrubFiles(s *store.Store, path string, main bool) {
	sfx := index.Sidecars
	if main {
		sfx = append([]string{""}, sfx...)
	}
	for _, x := range sfx {
		if r := index.Scrub(path + x); r != "" {
			s.Log("index: not zeroing: %s", r)
		}
	}
}

// cleanRebuilds removes the index.db.rebuild-* files a crashed upgrade left.
// The exclusive lock is taken only when there is something to remove, so no
// running upgrade loses its file.
func cleanRebuilds(s *store.Store, path string) {
	if len(index.RebuildFiles(path)) == 0 {
		return
	}
	a := &App{Store: s}
	unlock, err := a.indexLock(true)
	if err != nil {
		s.Log("index: cleaning rebuild files: %v", err)
		return
	}
	defer unlock()
	n, skipped := index.CleanRebuilds(path)
	for _, r := range skipped {
		s.Log("index: left in place: %s", r)
	}
	if n > 0 {
		s.Log("index: removed %d leftover rebuild files", n)
	}
}

// indexLock takes a flock on <home>/.index.lock: exclusive for a rebuild,
// shared for a single upsert or delete. A rebuild lists manifests and then
// replaces the whole index, so a write that lands between those two steps
// would be lost; the shared lock makes such a write wait until the rebuild
// is done, and then apply on top of it.
func (a *App) indexLock(exclusive bool) (func(), error) {
	f, err := os.OpenFile(filepath.Join(a.Store.Dir(), ".index.lock"), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	how := syscall.LOCK_SH
	if exclusive {
		how = syscall.LOCK_EX
	}
	if err := syscall.Flock(int(f.Fd()), how); err != nil {
		f.Close()
		return nil, err
	}
	return func() { f.Close() }, nil
}

func (a *App) rebuildIfEmpty() error {
	if n, err := a.Index.Count(); err != nil || n > 0 {
		return err
	}
	unlock, err := a.indexLock(true)
	if err != nil {
		return err
	}
	defer unlock()
	if n, err := a.Index.Count(); err != nil || n > 0 { // another process rebuilt it
		return err
	}
	_, _, err = a.rebuild()
	return err
}

// Close closes the index.
func (a *App) Close() error { return a.Index.Close() }

func (a *App) upsert(m *manifest.Manifest) {
	unlock, err := a.indexLock(false)
	if err == nil {
		err = a.Index.Upsert(m)
		unlock()
	}
	if err != nil {
		a.Store.Log("index: upsert %s failed: %v; run coal reindex", m.ID, err)
	}
}

// Create writes a new manifest and indexes it.
func (a *App) Create(m *manifest.Manifest, op store.Op) error {
	if err := a.Store.Create(m, op); err != nil {
		return err
	}
	a.upsert(m)
	return nil
}

// Update applies fn through the store's rev check and reindexes the result.
func (a *App) Update(id string, expectedRev int, fn func(*manifest.Manifest) error, op store.Op) (*manifest.Manifest, error) {
	m, err := a.Store.Update(id, expectedRev, fn, op)
	if err != nil {
		return m, err
	}
	a.upsert(m)
	return m, nil
}

// RegisterArtifact registers an artifact and reindexes its manifest.
func (a *App) RegisterArtifact(id string, in store.ArtifactInput, op store.Op) (*manifest.Artifact, error) {
	art, err := a.Store.RegisterArtifact(id, in, op)
	if err != nil {
		return art, err
	}
	if m, err := a.Store.Get(id); err != nil {
		a.Store.Log("index: reading %s after registering an artifact failed: %v; run coal reindex", id, err)
	} else {
		a.upsert(m)
	}
	return art, nil
}

// Remove moves a manifest to the trash and drops it from the index. It
// returns the trash path.
func (a *App) Remove(id string, op store.Op) (string, error) {
	dst, err := a.Store.Remove(id, op)
	if err != nil {
		return dst, err
	}
	unlock, err := a.indexLock(false)
	if err == nil {
		err = a.Index.Delete(id)
		unlock()
	}
	if err != nil {
		a.Store.Log("index: delete %s failed: %v; run coal reindex", id, err)
	}
	return dst, nil
}

// Search runs an index search.
func (a *App) Search(q string, opts index.SearchOpts) ([]index.Result, error) {
	return a.Index.Search(q, opts)
}

// Get reads one manifest from the store.
func (a *App) Get(id string) (*manifest.Manifest, error) { return a.Store.Get(id) }

// Resolve turns an id or unique id prefix into an id.
func (a *App) Resolve(prefix string) (string, error) { return a.Store.Resolve(prefix) }

// Reindex rebuilds the index from manifests/ alone. Files that do not
// parse or validate are skipped and logged.
func (a *App) Reindex() (indexed, skipped int, err error) {
	unlock, err := a.indexLock(true)
	if err != nil {
		return 0, 0, err
	}
	defer unlock()
	return a.rebuild()
}

// rebuild lists and rebuilds; the caller holds the exclusive index lock.
func (a *App) rebuild() (indexed, skipped int, err error) {
	ms, errs := a.Store.List()
	for _, e := range errs {
		a.Store.Log("reindex: skipped: %v", e)
	}
	return len(ms), len(errs), a.Index.Rebuild(ms)
}
