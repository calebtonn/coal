package store

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/calebtonn/coal/internal/manifest"
)

// linkBomb builds s0 -> ., s_i -> s_{i-1}/s_{i-1} in dir and returns s_n.
func linkBomb(t *testing.T, dir string, n int) string {
	t.Helper()
	must(t, os.Symlink(".", filepath.Join(dir, "s0")))
	for i := 1; i <= n; i++ {
		prev := fmt.Sprintf("s%d", i-1)
		must(t, os.Symlink(prev+"/"+prev, filepath.Join(dir, fmt.Sprintf("s%d", i))))
	}
	return filepath.Join(dir, fmt.Sprintf("s%d", n))
}

// markedProject returns a store, a manifest and a marked project folder.
func markedProject(t *testing.T) (*Store, *manifest.Manifest, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	proj := filepath.Join(home, "proj")
	must(t, os.MkdirAll(proj, 0o700))
	s, m := confineSetup(t, manifest.Context{Kind: "path", Key: proj})
	markProject(t, proj, m.ID)
	return s, m, proj
}

// A symlink bomb shipped in a repo must not make one confined
// registration slow, and is refused with the confinement error.
func TestResolveLooseLinkBombIsBounded(t *testing.T) {
	s, m, proj := markedProject(t)
	bomb := linkBomb(t, proj, 20)
	start := time.Now()
	err := confined(s, m.ID, filepath.Join(bomb, "x.txt"))
	took := time.Since(start)
	if !isConfined(err) {
		t.Errorf("bomb: %v", err)
	}
	if took > time.Second {
		t.Errorf("bomb took %v", took)
	}
}

// A long chain of links to an outside file, missing or existing, gets the
// byte-identical confinement error.
func TestResolveLooseLongChainSameError(t *testing.T) {
	s, m, proj := markedProject(t)
	outside := t.TempDir()
	must(t, os.WriteFile(filepath.Join(outside, "exists.txt"), []byte("x"), 0o600))
	// One chain of 41 links inside the project; only its last target
	// changes, so the registered path is the same in both cases.
	chain := func(target string) {
		os.Remove(filepath.Join(proj, "c0"))
		must(t, os.Symlink(target, filepath.Join(proj, "c0")))
		for i := 1; i <= 41; i++ {
			l := filepath.Join(proj, fmt.Sprintf("c%d", i))
			if _, err := os.Lstat(l); err == nil {
				continue
			}
			must(t, os.Symlink(fmt.Sprintf("c%d", i-1), l))
		}
	}
	top := filepath.Join(proj, "c41")
	chain(filepath.Join(outside, "missing.txt"))
	e1 := confined(s, m.ID, top)
	chain(filepath.Join(outside, "exists.txt"))
	e2 := confined(s, m.ID, top)
	if !isConfined(e1) || !isConfined(e2) {
		t.Fatalf("missing: %v; exists: %v", e1, e2)
	}
	if e1.Error() != e2.Error() {
		t.Errorf("errors differ:\nmissing %q\nexists  %q", e1, e2)
	}
}

// On Linux ~/Documents and ~/documents are different folders, so a
// context in one must not vouch for a marker in the other.
func TestPathContextCaseSensitiveOnLinux(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux is case-sensitive")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	upper := filepath.Join(home, "Documents")
	lower := filepath.Join(home, "documents")
	must(t, os.MkdirAll(upper, 0o700))
	must(t, os.MkdirAll(lower, 0o700))
	// Two records: the caller's, whose context is ~/Documents, and the
	// one the marker names, whose context is ~/documents. The marker walk
	// starts at ~/Documents, finds the marker, and asks whether the named
	// record has a path context in ~/Documents.
	s, caller := confineSetup(t, manifest.Context{Kind: "path", Key: upper})
	named := manifest.New("Other project", manifest.SourceUser, manifest.Provenance{Tool: "coal-cli"})
	named.Contexts = []manifest.Context{{Kind: "path", Key: lower}}
	must(t, s.Create(named, Op{Tool: "test", Action: "create"}))
	markProject(t, upper, named.ID)
	page := filepath.Join(upper, "a.txt")
	must(t, os.WriteFile(page, []byte("x"), 0o600))
	if err := confined(s, caller.ID, page); !isConfined(err) {
		t.Errorf("case-different context accepted: %v", err)
	}
	// Control: a marker in ~/documents counts.
	must(t, os.Remove(filepath.Join(upper, ".coal")))
	markProject(t, lower, named.ID)
	must(t, os.WriteFile(filepath.Join(lower, "b.txt"), []byte("x"), 0o600))
	if err := confined(s, named.ID, filepath.Join(lower, "b.txt")); err != nil {
		t.Errorf("same-case context refused: %v", err)
	}
}
