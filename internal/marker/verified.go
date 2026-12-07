package marker

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

// FindVerified returns the nearest directory at or above cwd that holds a
// .coal marker COAL can vouch for, as a resolved path. A marker is a file
// anyone can write, so a name in it authorizes nothing by itself. It counts
// only when all of these hold:
//
//   - it is a regular file, not a link, of at most 64 KiB;
//   - it is owned by the current user;
//   - it holds a valid UUIDv7 manifest and at least one id among manifest
//     and manifests satisfies known(id, dir). The store's known requires
//     that the named record exists and has a path context in this folder,
//     the kind coal new, the hooks or the importer write. A .coal that
//     came with a cloned repo, an archive, or a download, even one that
//     names a real record whose project is somewhere else, counts for
//     nothing;
//   - it has exactly one hard link, so a second name cannot stand in for
//     a marker the store already trusts;
//   - its directory is not Unanchored (the root, the home directory or a
//     parent of it).
//
// A marker that fails is skipped and the walk continues upward. Nothing at
// or above an Unanchored directory is read.
func FindVerified(cwd string, known func(id, dir string) bool) (dir string, ok bool) {
	for d := resolve(cwd); ; d = filepath.Dir(d) {
		if Unanchored(d) {
			return "", false
		}
		if verifiedAt(filepath.Join(d, FileName), known) {
			return d, true
		}
		if d == filepath.Dir(d) {
			return "", false
		}
	}
}

func verifiedAt(path string, known func(id, dir string) bool) bool {
	fi, err := os.Lstat(path)
	if err != nil || !singleOwnedFile(fi) {
		return false
	}
	// Open without following a link swapped in after the Lstat, and check
	// the descriptor again.
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return false
	}
	defer f.Close()
	fst, err := f.Stat()
	if err != nil || !singleOwnedFile(fst) || !os.SameFile(fi, fst) {
		return false
	}
	b, err := io.ReadAll(io.LimitReader(f, 64<<10+1))
	if err != nil || len(b) > 64<<10 {
		return false
	}
	var m markerFile
	if json.Unmarshal(b, &m) != nil || !validID(m.Manifest) {
		return false
	}
	for _, id := range listWith(m.Manifests, m.Manifest) {
		if known(id, filepath.Dir(path)) {
			return true
		}
	}
	return false
}

func ownedByUs(fi os.FileInfo) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == os.Getuid()
}

// singleOwnedFile reports a regular file we own, of at most 64 KiB, with
// exactly one hard link.
func singleOwnedFile(fi os.FileInfo) bool {
	if !fi.Mode().IsRegular() || fi.Size() > 64<<10 || !ownedByUs(fi) {
		return false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && uint64(st.Nlink) == 1
}
