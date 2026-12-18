package store

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// #57: a changed body is refused, re-registering repairs it and keeps
// the changed bytes in trash/, and Verify reports changed, missing and
// orphaned bodies.
func TestVerifyArtifacts(t *testing.T) {
	s, m := setup(t)
	dir := t.TempDir()
	page := filepath.Join(dir, "a.html")
	must(t, os.WriteFile(page, []byte("<p>budget</p>"), 0o600))
	a, err := s.RegisterArtifact(m.ID, ArtifactInput{Path: page, Unconfined: true}, Op{})
	must(t, err)
	body := s.ArtifactPath(a.Hash)
	if b, err := s.ReadArtifact(a.Hash); err != nil || string(b) != "<p>budget</p>" {
		t.Fatalf("read: %q %v", b, err)
	}
	if r, err := s.Verify(); err != nil || !r.OK() || r.Checked != 1 || len(r.Orphaned) != 0 {
		t.Fatalf("clean verify: %+v %v", r, err)
	}

	must(t, os.WriteFile(body, []byte("<script>evil()</script>"), 0o600))
	if _, err := s.ReadArtifact(a.Hash); !errors.Is(err, ErrHashMismatch) {
		t.Errorf("read of a changed body: %v", err)
	}
	if f, err := s.OpenArtifact(a.Hash); !errors.Is(err, ErrHashMismatch) || f != nil {
		t.Errorf("open of a changed body: %v", err)
	}
	r, err := s.Verify()
	if err != nil || r.OK() || len(r.Mismatched) != 1 || r.Mismatched[0] != filepath.Base(body) {
		t.Errorf("verify after change: %+v %v", r, err)
	}

	// Registering the same file again repairs the body in place.
	must(t, os.WriteFile(page, []byte("<p>budget</p>"), 0o600))
	_, err = s.RegisterArtifact(m.ID, ArtifactInput{Path: page, Unconfined: true}, Op{})
	must(t, err)
	if b, err := s.ReadArtifact(a.Hash); err != nil || string(b) != "<p>budget</p>" {
		t.Errorf("after repair: %q %v", b, err)
	}
	if fi, _ := os.Stat(body); fi.Mode().Perm() != 0o600 {
		t.Errorf("repaired body mode %v", fi.Mode())
	}
	trashed, _ := filepath.Glob(filepath.Join(s.Dir(), "trash", "artifact-*.mismatch"))
	if len(trashed) != 1 {
		t.Fatalf("changed body not kept in trash: %v", trashed)
	}
	if b, _ := os.ReadFile(trashed[0]); string(b) != "<script>evil()</script>" {
		t.Errorf("trash holds %q", b)
	}

	// Missing and orphaned bodies.
	must(t, os.Rename(body, body+".moved"))
	orphan := filepath.Join(s.Dir(), "artifacts", strings.Repeat("ab", 32))
	must(t, os.WriteFile(orphan, []byte("x"), 0o600))
	r, err = s.Verify()
	if err != nil || r.OK() || len(r.Missing) != 1 || !strings.Contains(r.Missing[0], m.ID) ||
		len(r.Orphaned) != 1 || r.Orphaned[0] != filepath.Base(orphan) {
		t.Errorf("verify missing and orphan: %+v %v", r, err)
	}
	if _, err := s.ReadArtifact(a.Hash); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("read of a missing body: %v", err)
	}
}

// A symlink or FIFO named like a body is never followed or waited on: it
// reads as changed, and registering the file again replaces it (#57).
func TestVerifySpecialFiles(t *testing.T) {
	s, m := setup(t)
	page := filepath.Join(t.TempDir(), "a.html")
	must(t, os.WriteFile(page, []byte("<p>a</p>"), 0o600))
	a, err := s.RegisterArtifact(m.ID, ArtifactInput{Path: page, Unconfined: true}, Op{})
	must(t, err)
	body := s.ArtifactPath(a.Hash)
	for name, plant := range map[string]func() error{
		"symlink": func() error { return os.Symlink("/dev/zero", body) },
		"fifo":    func() error { return syscall.Mkfifo(body, 0o600) },
	} {
		must(t, os.Remove(body))
		must(t, plant())
		if _, err := s.ReadArtifact(a.Hash); !errors.Is(err, ErrHashMismatch) {
			t.Errorf("%s: read %v", name, err)
		}
		if r, err := s.Verify(); err != nil || len(r.Mismatched) != 1 {
			t.Errorf("%s: verify %+v %v", name, r, err)
		}
		_, err = s.RegisterArtifact(m.ID, ArtifactInput{Path: page, Unconfined: true}, Op{})
		must(t, err)
		if b, err := s.ReadArtifact(a.Hash); err != nil || string(b) != "<p>a</p>" {
			t.Errorf("%s: after repair %q %v", name, b, err)
		}
	}
}
