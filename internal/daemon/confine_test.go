package daemon

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/calebtonn/coal/internal/app"
	"github.com/calebtonn/coal/internal/manifest"
	"github.com/calebtonn/coal/internal/store"
)

func bodies(t *testing.T, dir string) int {
	t.Helper()
	entries, _ := os.ReadDir(filepath.Join(dir, "artifacts"))
	return len(entries)
}

// seedProject makes a manifest whose project directory is a new temp dir.
func seedProject(t *testing.T, a *app.App) (*manifest.Manifest, string) {
	t.Helper()
	proj := t.TempDir()
	m := manifest.New("Budget tracker", manifest.SourceUser, manifest.Provenance{Tool: "test"})
	m.Contexts = []manifest.Context{{Kind: "path", Key: proj}}
	if err := a.Create(m, store.Op{Tool: "test"}); err != nil {
		t.Fatal(err)
	}
	return m, proj
}

// POST /api/manifests/{id}/artifacts with a path is confined to the
// manifest's project directories (#58) and never reads the data dir (#55).
func TestAddArtifactPathConfinement(t *testing.T) {
	a := openApp(t)
	srv := start(t, a, fstest.MapFS{})
	m, proj := seedProject(t, a)
	url := "/api/manifests/" + m.ID + "/artifacts"

	ok := filepath.Join(proj, "page.html")
	os.WriteFile(ok, []byte("<p>x</p>"), 0o600)
	res, body := do(t, srv, "POST", url, `{"path":`+jsonString(ok)+`}`)
	want(t, res, body, 201)

	outside := filepath.Join(t.TempDir(), "other.html")
	os.WriteFile(outside, []byte("<p>y</p>"), 0o600)
	n := bodies(t, a.Store.Dir())
	res, body = do(t, srv, "POST", url, `{"path":`+jsonString(outside)+`}`)
	if res.StatusCode < 400 || !strings.Contains(string(body), "outside this manifest's project directories") {
		t.Fatalf("outside: %d %s", res.StatusCode, body)
	}

	// The data dir: config.json directly and through a link in the project.
	cfg := filepath.Join(a.Store.Dir(), "config.json")
	os.WriteFile(cfg, []byte(`{"skippedHashSalt":"x"}`), 0o600)
	link := filepath.Join(proj, "cfg.json")
	if err := os.Symlink(cfg, link); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{cfg, link} {
		res, body = do(t, srv, "POST", url, `{"path":`+jsonString(p)+`}`)
		want(t, res, body, 201)
		if !strings.Contains(string(body), `"skipped":"sensitive location: COAL data dir"`) {
			t.Errorf("%s: %s", p, body)
		}
	}
	if got := bodies(t, a.Store.Dir()); got != n {
		t.Errorf("%d bodies, had %d", got, n)
	}

	// A manifest with no path context accepts no path.
	bare := manifest.New("No project", manifest.SourceUser, manifest.Provenance{Tool: "test"})
	if err := a.Create(bare, store.Op{Tool: "test"}); err != nil {
		t.Fatal(err)
	}
	res, body = do(t, srv, "POST", "/api/manifests/"+bare.ID+"/artifacts", `{"path":`+jsonString(ok)+`}`)
	if res.StatusCode < 400 {
		t.Fatalf("no context: %d %s", res.StatusCode, body)
	}
}
