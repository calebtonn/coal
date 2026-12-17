package store

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/calebtonn/coal/internal/index"
	"github.com/calebtonn/coal/internal/manifest"
)

func withUmask022(t *testing.T) {
	old := syscall.Umask(0o022)
	t.Cleanup(func() { syscall.Umask(old) })
}

func noLooseBits(t *testing.T, root string) {
	t.Helper()
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		fi, err := os.Lstat(p)
		if err != nil {
			return err
		}
		if fi.Mode()&os.ModeSymlink == 0 && fi.Mode().Perm()&0o077 != 0 {
			t.Errorf("%s has mode %v", p, fi.Mode().Perm())
		}
		return nil
	})
	must(t, err)
}

func TestOpenTightensLooseRoot(t *testing.T) {
	needGit(t)
	withUmask022(t)
	root := filepath.Join(t.TempDir(), "coal")
	must(t, os.Mkdir(root, 0o755))
	must(t, os.Chmod(root, 0o755))
	must(t, os.Mkdir(filepath.Join(root, "queue"), 0o755))
	must(t, os.Chmod(filepath.Join(root, "queue"), 0o755))
	s, err := Open(root)
	must(t, err)
	m := manifest.New("Budget", manifest.SourceUser, manifest.Provenance{Tool: "coal-cli"})
	must(t, s.Create(m, Op{Tool: "test", Action: "create"}))
	ix, err := index.Open(filepath.Join(root, "index.db"))
	must(t, err)
	defer ix.Close()
	for _, p := range []string{root, filepath.Join(root, ".git")} {
		if fi, err := os.Stat(p); err != nil || fi.Mode().Perm() != 0o700 {
			t.Errorf("%s: %v %v", p, fi, err)
		}
	}
	for _, sfx := range append([]string{""}, index.Sidecars...) {
		if fi, err := os.Stat(filepath.Join(root, "index.db"+sfx)); err == nil && fi.Mode().Perm() != 0o600 {
			t.Errorf("index.db%s is %v", sfx, fi.Mode().Perm())
		}
	}
	log, _ := os.ReadFile(filepath.Join(root, "logs", "coal.log"))
	if !strings.Contains(string(log), "tightened") {
		t.Errorf("no tighten line in log: %q", log)
	}
	noLooseBits(t, root)
}

func TestOpenRefusesSymlinkRoot(t *testing.T) {
	withUmask022(t)
	tmp := t.TempDir()
	target := filepath.Join(tmp, "target")
	must(t, os.Mkdir(target, 0o700))
	link := filepath.Join(tmp, "link")
	must(t, os.Symlink(target, link))
	_, err := Open(link, WithHistory(false))
	if err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("err = %v", err)
	}
	if ents, _ := os.ReadDir(target); len(ents) != 0 {
		t.Errorf("target not empty: %v", ents)
	}
}

func TestOpenRefusesForeignOwner(t *testing.T) {
	root := filepath.Join(t.TempDir(), "coal")
	must(t, os.Mkdir(root, 0o700))
	old := rootOwnerUID
	rootOwnerUID = func() int { return os.Getuid() + 1 }
	t.Cleanup(func() { rootOwnerUID = old })
	_, err := Open(root, WithHistory(false))
	if err == nil || !strings.Contains(err.Error(), "owned by") {
		t.Fatalf("err = %v", err)
	}
	if ents, _ := os.ReadDir(root); len(ents) != 0 {
		t.Errorf("root not empty: %v", ents)
	}
}

func TestOpenTightensExistingGit(t *testing.T) {
	needGit(t)
	withUmask022(t)
	root := filepath.Join(t.TempDir(), "coal")
	s, err := Open(root)
	must(t, err)
	m := manifest.New("Budget", manifest.SourceUser, manifest.Provenance{Tool: "coal-cli"})
	must(t, s.Create(m, Op{Tool: "test", Action: "create"}))
	must(t, filepath.WalkDir(filepath.Join(root, ".git"), func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.Type()&fs.ModeSymlink != 0 {
			return err
		}
		if d.IsDir() {
			return os.Chmod(p, 0o755)
		}
		return os.Chmod(p, 0o644)
	}))
	_, err = Open(root)
	must(t, err)
	noLooseBits(t, root)
}
