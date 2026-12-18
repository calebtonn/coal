package store

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
)

// ErrHashMismatch means a stored artifact body no longer has the SHA-256
// it is named by: the disk, a sync tool or another program changed it.
// Readers refuse to serve such a body (#57).
var ErrHashMismatch = errors.New("artifact body does not match its SHA-256")

func mismatch(hexHash string) error {
	return fmt.Errorf("%w: artifacts/%s was changed after COAL stored it; run coal verify, and add the file again with coal add to restore it", ErrHashMismatch, hexHash)
}

// fileHash returns the hex SHA-256 of what r holds, reading at most one
// byte past MaxBody: a longer file cannot be a stored body anyway.
func fileHash(r io.Reader) (string, error) {
	h := sha256.New()
	if _, err := io.Copy(h, io.LimitReader(r, MaxBody+1)); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// errNotRegular means artifacts/<hex> is a symlink, FIFO, device or
// directory; it is treated as a changed body.
var errNotRegular = errors.New("not a regular file")

// openBody opens p for reading without following a symlink and without
// blocking on a FIFO, and only if it is a regular file, so a planted
// special file cannot hang a hook or point a reader elsewhere.
func openBody(p string) (*os.File, error) {
	f, err := os.OpenFile(p, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, syscall.ELOOP) {
		return nil, errNotRegular
	} else if err != nil {
		return nil, err
	}
	fi, err := f.Stat()
	if err == nil && !fi.Mode().IsRegular() {
		err = errNotRegular
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// OpenArtifact opens the stored body for hash ("sha256:<hex>" or
// "<hex>"), checks that its content still has that hash, and returns it
// positioned at the start. A body that does not match is closed and
// ErrHashMismatch is returned, so no caller serves changed bytes (#57).
func (s *Store) OpenArtifact(hash string) (*os.File, error) {
	p := s.ArtifactPath(hash)
	if p == "" {
		return nil, fmt.Errorf("%q is not a sha256 artifact hash", hash)
	}
	f, err := openBody(p)
	if errors.Is(err, errNotRegular) {
		return nil, mismatch(filepath.Base(p))
	} else if err != nil {
		return nil, err
	}
	got, err := fileHash(f)
	if err == nil && got != filepath.Base(p) {
		err = mismatch(filepath.Base(p))
	}
	if err == nil {
		_, err = f.Seek(0, io.SeekStart)
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// ReadArtifact returns a stored body after checking its hash.
func (s *Store) ReadArtifact(hash string) ([]byte, error) {
	f, err := s.OpenArtifact(hash)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}

// storeBody writes body as artifacts/<hexHash>. When a file with that name
// exists and holds the right bytes it is kept; when it holds anything
// else, it is moved to trash/ and the good body is written in its place,
// so registering the same file again repairs a damaged body (#57).
func (s *Store) storeBody(hexHash string, body []byte) error {
	p := filepath.Join(s.dir, "artifacts", hexHash)
	got := ""
	f, err := openBody(p)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return writeAtomic(p, body)
	case errors.Is(err, errNotRegular):
		// Treated as changed: moved to trash below, then replaced.
	case err != nil:
		return err
	default:
		got, err = fileHash(f)
		f.Close()
		if err != nil {
			return err
		}
	}
	if got == hexHash {
		return nil
	}
	// Never delete: keep the damaged bytes in the trash for inspection.
	stamp := time.Now().UTC().Format("20060102T150405.000000000Z")
	dst := filepath.Join(s.dir, "trash", "artifact-"+hexHash+"."+stamp+".mismatch")
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	// Another process may have repaired it first; then just write.
	if err := os.Rename(p, dst); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	s.Log("artifact %s did not match its SHA-256; moved it to %s and stored the registered file again", hexHash, dst)
	return writeAtomic(p, body)
}

// VerifyReport is what Verify found.
type VerifyReport struct {
	Checked    int      // bodies that a manifest refers to and that were hashed
	Mismatched []string // hex hashes whose body does not match
	Missing    []string // hex hashes a manifest refers to with no body, "<hex> (<manifest id>)"
	Orphaned   []string // bodies in artifacts/ that no manifest refers to
	Unreadable []string // "<hex>: <error>" for bodies that could not be read
}

// OK reports whether every referenced body is present and intact.
// Orphaned bodies do not count against it: a manifest moved to trash/
// leaves its bodies behind on purpose.
func (r VerifyReport) OK() bool {
	return len(r.Mismatched) == 0 && len(r.Missing) == 0 && len(r.Unreadable) == 0
}

// Verify hashes every artifact body that a manifest in manifests/ refers
// to, through artifacts[].hash and every versions[].hash, and lists the
// ones that do not match, are missing, or are in artifacts/ with no
// manifest referring to them. Versions recorded as skipped have no body
// and are not checked. It changes nothing (#57).
func (s *Store) Verify() (VerifyReport, error) {
	var r VerifyReport
	ms, errs := s.List()
	if len(errs) > 0 {
		return r, fmt.Errorf("cannot read every manifest, so the check would be incomplete: %w", errors.Join(errs...))
	}
	refs := map[string]string{} // hex -> first manifest id
	add := func(id, hash, skipped string) {
		if skipped != "" || !strings.HasPrefix(hash, "sha256:") {
			return
		}
		h := strings.TrimPrefix(hash, "sha256:")
		if _, ok := refs[h]; !ok && hexPattern.MatchString(h) {
			refs[h] = id
		}
	}
	for _, m := range ms {
		for _, a := range m.Artifacts {
			add(m.ID, a.Hash, a.Skipped)
			for _, v := range a.Versions {
				add(m.ID, v.Hash, v.Skipped)
			}
		}
	}
	hexes := make([]string, 0, len(refs))
	for h := range refs {
		hexes = append(hexes, h)
	}
	sort.Strings(hexes)
	for _, h := range hexes {
		f, err := s.OpenArtifact(h)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			r.Missing = append(r.Missing, h+" ("+refs[h]+")")
		case errors.Is(err, ErrHashMismatch):
			r.Checked++
			r.Mismatched = append(r.Mismatched, h)
		case err != nil:
			r.Unreadable = append(r.Unreadable, h+": "+err.Error())
		default:
			f.Close()
			r.Checked++
		}
	}
	ents, err := os.ReadDir(filepath.Join(s.dir, "artifacts"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return r, err
	}
	for _, e := range ents {
		if _, ok := refs[e.Name()]; !ok && hexPattern.MatchString(e.Name()) {
			r.Orphaned = append(r.Orphaned, e.Name())
		}
	}
	return r, nil
}
