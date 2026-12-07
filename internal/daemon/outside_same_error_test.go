package daemon

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
)

// The HTTP twin of the MCP test: one link inside a marked project,
// probe, is pointed in turn at an outside file that exists, one that
// does not, a sensitive file that exists and a sensitive one that does
// not. All four requests must get the same status and the byte-identical
// body (#58, security review).
func TestAddArtifactOutsidePathSameError(t *testing.T) {
	a := openApp(t)
	srv := start(t, a, fstest.MapFS{})
	m, proj := seedProject(t, a)
	url := "/api/manifests/" + m.ID + "/artifacts"
	home := t.TempDir()
	t.Setenv("HOME", home)
	docs := filepath.Join(t.TempDir(), "Documents")
	os.MkdirAll(docs, 0o700)
	os.WriteFile(filepath.Join(docs, "x.txt"), []byte("plain"), 0o600)
	os.MkdirAll(filepath.Join(home, ".ssh"), 0o700)
	os.WriteFile(filepath.Join(home, ".ssh", "config"), []byte("Host private"), 0o600)
	probe := filepath.Join(proj, "probe")
	n := bodies(t, a.Store.Dir())
	variants := []struct{ name, target string }{
		{"outside, exists", filepath.Join(docs, "x.txt")},
		{"outside, missing", filepath.Join(docs, "nope.txt")},
		{"sensitive, exists", filepath.Join(home, ".ssh", "config")},
		{"sensitive, missing", filepath.Join(home, ".ssh", "nope")},
	}
	var firstStatus int
	var firstBody string
	for i, v := range variants {
		if err := os.Remove(probe); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		if err := os.Symlink(v.target, probe); err != nil {
			t.Fatal(err)
		}
		res, body := do(t, srv, "POST", url, `{"path":`+jsonString(probe)+`}`)
		if res.StatusCode < 400 {
			t.Errorf("%s: status %d, stored: %s", v.name, res.StatusCode, body)
			continue
		}
		if i == 0 {
			firstStatus, firstBody = res.StatusCode, string(body)
			continue
		}
		if res.StatusCode != firstStatus || string(body) != firstBody {
			t.Errorf("%s: status %d body %q, first was %d %q", v.name, res.StatusCode, body, firstStatus, firstBody)
		}
	}
	if firstStatus != 400 {
		t.Errorf("status %d, want 400", firstStatus)
	}
	if got := bodies(t, a.Store.Dir()); got != n {
		t.Errorf("%d bodies, had %d", got, n)
	}
}
