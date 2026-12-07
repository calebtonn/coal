package daemon

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/calebtonn/coal/internal/app"
	"github.com/calebtonn/coal/internal/manifest"
	"github.com/calebtonn/coal/internal/marker"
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
	if err := marker.Write(proj, m.ID); err != nil {
		t.Fatal(err)
	}
	return m, proj
}

// A path context alone authorizes nothing: without a verified marker the
// registration is a 400 and nothing is stored (H1).
func TestAddArtifactNeedsMarker(t *testing.T) {
	a := openApp(t)
	srv := start(t, a, fstest.MapFS{})
	home := t.TempDir()
	t.Setenv("HOME", home)
	docs := filepath.Join(home, "Documents")
	if err := os.MkdirAll(docs, 0o700); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(docs, "private.txt")
	os.WriteFile(secret, []byte("private"), 0o600)
	m := manifest.New("Minted", manifest.SourceModel, manifest.Provenance{Tool: "test"})
	m.Contexts = []manifest.Context{{Kind: "path", Key: docs}}
	if err := a.Create(m, store.Op{Tool: "test"}); err != nil {
		t.Fatal(err)
	}
	url := "/api/manifests/" + m.ID + "/artifacts"
	res, body := do(t, srv, "POST", url, `{"path":`+jsonString(secret)+`}`)
	want(t, res, body, 400)
	// A missing file outside any marked folder looks the same.
	res, body = do(t, srv, "POST", url, `{"path":`+jsonString(filepath.Join(docs, "nope.txt"))+`}`)
	want(t, res, body, 400)
	if n := bodies(t, a.Store.Dir()); n != 0 {
		t.Errorf("%d bodies stored", n)
	}

	// In a marked project: a subdirectory works, a missing file is a 400,
	// a sibling with the same name prefix is refused.
	pm, proj := seedProject(t, a)
	sub := filepath.Join(proj, "sub")
	os.MkdirAll(sub, 0o700)
	os.WriteFile(filepath.Join(sub, "a.html"), []byte("<p>a</p>"), 0o600)
	pm.Contexts = []manifest.Context{{Kind: "path", Key: sub}}
	if _, err := a.Update(pm.ID, 0, func(m *manifest.Manifest) error { m.Contexts = pm.Contexts; return nil }, store.Op{Tool: "test"}); err != nil {
		t.Fatal(err)
	}
	purl := "/api/manifests/" + pm.ID + "/artifacts"
	res, body = do(t, srv, "POST", purl, `{"path":`+jsonString(filepath.Join(sub, "a.html"))+`}`)
	want(t, res, body, 201)
	res, body = do(t, srv, "POST", purl, `{"path":`+jsonString(filepath.Join(proj, "missing.html"))+`}`)
	want(t, res, body, 400)
	sib := proj + "-copy"
	os.MkdirAll(sib, 0o700)
	os.WriteFile(filepath.Join(sib, "a.html"), []byte("<p>s</p>"), 0o600)
	res, body = do(t, srv, "POST", purl, `{"path":`+jsonString(filepath.Join(sib, "a.html"))+`}`)
	want(t, res, body, 400)
	t.Cleanup(func() { os.RemoveAll(sib) })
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
	if res.StatusCode < 400 || !strings.Contains(string(body), "is not inside a folder where COAL is in use; send the content inline, or ask the user to run coal add --artifact from a terminal") {
		t.Fatalf("outside: %d %s", res.StatusCode, body)
	}

	// The data dir sits outside the marked folder, so it is refused with
	// the same confinement error as any other outside path, including
	// through a project link, and nothing is stored (#55, #58).
	cfg := filepath.Join(a.Store.Dir(), "config.json")
	os.WriteFile(cfg, []byte(`{"skippedHashSalt":"x"}`), 0o600)
	link := filepath.Join(proj, "cfg.json")
	if err := os.Symlink(cfg, link); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{cfg, link} {
		res, body = do(t, srv, "POST", url, `{"path":`+jsonString(p)+`}`)
		if res.StatusCode < 400 || !strings.Contains(string(body), "is not inside a folder where COAL is in use; send the content inline, or ask the user to run coal add --artifact from a terminal") {
			t.Errorf("%s: %d %s", p, res.StatusCode, body)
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
