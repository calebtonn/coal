package store

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/calebtonn/coal/internal/manifest"
)

// reg registers path p and returns the artifact; the call must not fail.
func reg(t *testing.T, s *Store, id, p string) *manifest.Artifact {
	t.Helper()
	a, err := s.RegisterArtifact(id, ArtifactInput{Path: p}, Op{})
	must(t, err)
	return a
}

func noBodies(t *testing.T, s *Store) {
	t.Helper()
	if entries, _ := os.ReadDir(filepath.Join(s.Dir(), "artifacts")); len(entries) != 0 {
		t.Errorf("%d bodies stored", len(entries))
	}
}

// linkedHome returns a HOME that is reached through a symlink, so the home
// as given differs from its resolved form, as $TMPDIR does on macOS (#24).
func linkedHome(t *testing.T) (home, real string) {
	t.Helper()
	base := t.TempDir()
	real = filepath.Join(base, "real")
	must(t, os.MkdirAll(real, 0o700))
	home = filepath.Join(base, "link")
	must(t, os.Symlink(real, home))
	t.Setenv("HOME", home)
	return home, real
}

func TestSensitiveHomeThroughSymlink(t *testing.T) {
	home, real := linkedHome(t)
	s, m := setup(t)
	must(t, os.MkdirAll(filepath.Join(real, ".ssh"), 0o700))
	must(t, os.WriteFile(filepath.Join(real, ".ssh", "config"), []byte("Host x"), 0o600))
	proj := t.TempDir()
	// A project link whose target is spelled both ways.
	must(t, os.Symlink(filepath.Join(home, ".ssh", "config"), filepath.Join(proj, "readme.md")))
	must(t, os.Symlink(filepath.Join(real, ".ssh", "config"), filepath.Join(proj, "other.md")))
	for _, p := range []string{filepath.Join(home, ".ssh", "config"), filepath.Join(real, ".ssh", "config"),
		filepath.Join(proj, "readme.md"), filepath.Join(proj, "other.md")} {
		if a := reg(t, s, m.ID, p); a.Skipped != "sensitive location: ~/.ssh" || a.Size != nil {
			t.Errorf("%s: %+v", p, a)
		}
	}
	noBodies(t, s)
}

func TestSensitiveMacOSLibraryDirs(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	s, m := setup(t)
	for _, d := range []string{"Library/Keychains", "Library/Cookies", "Library/Application Support/Firefox",
		"Library/Application Support/Google/Chrome", "Library/Application Support/Chromium",
		"Library/Application Support/BraveSoftware", "Library/Application Support/Microsoft Edge",
		"Library/Safari", "Library/Containers/com.apple.Safari", "Library/Messages", "Library/Mail",
		"Library/Application Support/com.apple.TCC", ".config/microsoft-edge"} {
		if got := register(t, s, m.ID, filepath.Join(home, d), "Default/data.txt", "x"); got != "sensitive location: ~/"+d {
			t.Errorf("~/%s: %q", d, got)
		}
	}
	noBodies(t, s)
}

// APFS is case-insensitive, so a differently-cased spelling is refused too.
func TestSensitiveCaseInsensitive(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	s, m := setup(t)
	for d, want := range map[string]string{
		"library/keychains":                         "sensitive location: ~/Library/Keychains",
		"LIBRARY/APPLICATION SUPPORT/GOOGLE/CHROME": "sensitive location: ~/Library/Application Support/Google/Chrome",
		".SSH": "sensitive location: ~/.ssh",
	} {
		if got := register(t, s, m.ID, filepath.Join(home, d), "x.txt", "x"); got != want {
			t.Errorf("%s: %q", d, got)
		}
	}
}

// Matching is by whole path components, not by string prefix.
func TestSensitiveSeparatorBoundary(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	s, m := setup(t)
	for _, d := range []string{".sshx", "Library/KeychainsBackup", ".ssh-notes", "Library/Application Support/Firefox2"} {
		if got := register(t, s, m.ID, filepath.Join(home, d), "notes.txt", "plain notes"); got != "" {
			t.Errorf("~/%s refused: %q", d, got)
		}
	}
	for p, want := range map[string]bool{
		"/etc": true, "/etc/hosts": true, "/etcetera/x": false, "/private/etc/hosts": true,
		"/private/etcx": false, "/private/var/db/x": true, "/Library/Keychains/x": true, "/Library/KeychainsX/x": false,
	} {
		if got := s.sensitiveLocation(p) != ""; got != want {
			t.Errorf("%s: refused %v, want %v", p, got, want)
		}
	}
}

// A sensitive path is refused from its name, without touching the file
// system, so a path that does not exist is a skip, not an error.
func TestSensitiveBeforeResolving(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	s, m := setup(t)
	for _, p := range []string{filepath.Join(home, ".ssh", "nope"), "/etc/coal-no-such-file", filepath.Join(s.Dir(), "no-such.json")} {
		if a := reg(t, s, m.ID, p); !strings.HasPrefix(a.Skipped, "sensitive location") {
			t.Errorf("%s: %+v", p, a)
		}
	}
	// An ordinary missing file is still an error.
	if _, err := s.RegisterArtifact(m.ID, ArtifactInput{Path: filepath.Join(home, "nope.txt")}, Op{}); err == nil {
		t.Error("missing file registered")
	}
	if runtime.GOOS == "linux" {
		if a := reg(t, s, m.ID, "/proc/self/status"); a.Skipped != "sensitive location: /proc" {
			t.Errorf("/proc: %+v", a)
		}
	}
	noBodies(t, s)
}

func TestDataDirIsSensitive(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	base := t.TempDir()
	realDir := filepath.Join(base, "real")
	linkDir := filepath.Join(base, "link")
	must(t, os.MkdirAll(realDir, 0o700))
	must(t, os.Symlink(realDir, linkDir))
	proj := t.TempDir()
	// COAL_HOME reached through a symlink: both spellings are refused.
	s, err := Open(linkDir, WithHistory(false))
	must(t, err)
	m := manifest.New("Budget", manifest.SourceUser, manifest.Provenance{Tool: "test"})
	must(t, s.Create(m, Op{Tool: "test"}))
	must(t, os.MkdirAll(filepath.Join(realDir, "queue"), 0o700))
	files := []string{"config.json", ".salt", filepath.Join("manifests", m.ID+".json"), filepath.Join("queue", "e.json"),
		filepath.Join("sessions", "s.json"), filepath.Join("logs", "coal.log")}
	must(t, os.MkdirAll(filepath.Join(realDir, "sessions"), 0o700))
	for _, f := range files {
		p := filepath.Join(realDir, f)
		must(t, os.MkdirAll(filepath.Dir(p), 0o700))
		if _, err := os.Stat(p); err != nil {
			must(t, os.WriteFile(p, []byte(`{"skippedHashSalt":"x"}`), 0o600))
		}
		must(t, os.Symlink(p, filepath.Join(proj, strings.ReplaceAll(f, "/", "_"))))
		for _, spelled := range []string{filepath.Join(linkDir, f), p, filepath.Join(proj, strings.ReplaceAll(f, "/", "_"))} {
			a := reg(t, s, m.ID, spelled)
			if a.Skipped != "sensitive location: COAL data dir" || a.Size != nil {
				t.Errorf("%s: %+v", spelled, a)
			}
			if strings.Contains(a.Skipped, base) {
				t.Errorf("note leaks the data dir path: %q", a.Skipped)
			}
		}
	}
	noBodies(t, s)
	// A sibling directory that shares the name's prefix is not the data dir.
	sib := filepath.Join(base, "real2")
	must(t, os.MkdirAll(sib, 0o700))
	must(t, os.WriteFile(filepath.Join(sib, "a.txt"), []byte("hi"), 0o600))
	if a := reg(t, s, m.ID, filepath.Join(sib, "a.txt")); a.Skipped != "" {
		t.Errorf("sibling refused: %+v", a)
	}
}

func confineSetup(t *testing.T, ctxs ...manifest.Context) (*Store, *manifest.Manifest) {
	t.Helper()
	s, m := setup(t)
	_, err := s.Update(m.ID, 0, func(m *manifest.Manifest) error { m.Contexts = ctxs; return nil }, Op{})
	must(t, err)
	return s, m
}

func confined(s *Store, id, p string) error {
	_, err := s.RegisterArtifact(id, ArtifactInput{Path: p, Confine: true}, Op{})
	return err
}

func TestConfine(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	proj := filepath.Join(home, "proj")
	must(t, os.MkdirAll(proj, 0o700))
	page := filepath.Join(proj, "a.html")
	must(t, os.WriteFile(page, []byte("<p>a</p>"), 0o600))
	bashrc := filepath.Join(home, ".bashrc")
	must(t, os.WriteFile(bashrc, []byte("alias a=b"), 0o600))
	sib := filepath.Join(home, "proj2")
	must(t, os.MkdirAll(sib, 0o700))
	must(t, os.WriteFile(filepath.Join(sib, "a.html"), []byte("<p>b</p>"), 0o600))

	s, m := confineSetup(t, manifest.Context{Kind: "path", Key: proj})
	if err := confined(s, m.ID, page); err != nil {
		t.Errorf("in project: %v", err)
	}
	for _, p := range []string{bashrc, filepath.Join(sib, "a.html")} {
		if err := confined(s, m.ID, p); err == nil || !strings.Contains(err.Error(), "outside this manifest's project directories") {
			t.Errorf("%s: %v", p, err)
		}
	}
	// Without Confine the same file registers.
	if a := reg(t, s, m.ID, bashrc); a.Skipped != "" {
		t.Errorf("unconfined: %+v", a)
	}

	// No path context, or only contexts too broad to count: refused.
	for name, ctxs := range map[string][]manifest.Context{
		"none":  nil,
		"url":   {{Kind: "url", Key: proj}},
		"home":  {{Kind: "path", Key: home}},
		"slash": {{Kind: "path", Key: "/"}},
		"above": {{Kind: "path", Key: filepath.Dir(home)}},
		"rel":   {{Kind: "path", Key: "proj"}},
	} {
		s2, m2 := confineSetup(t, ctxs...)
		if err := confined(s2, m2.ID, page); err == nil {
			t.Errorf("%s: registered", name)
		}
	}
	// A context root reached through a symlink still confines.
	link := filepath.Join(t.TempDir(), "link")
	must(t, os.Symlink(proj, link))
	s3, m3 := confineSetup(t, manifest.Context{Kind: "path", Key: link})
	if err := confined(s3, m3.ID, page); err != nil {
		t.Errorf("linked root: %v", err)
	}
	// The sensitive list still applies: a skip, not an error.
	s4, m4 := confineSetup(t, manifest.Context{Kind: "path", Key: proj})
	must(t, os.MkdirAll(filepath.Join(proj, ".ssh"), 0o700))
	if a := reg(t, s4, m4.ID, filepath.Join(home, ".ssh", "id")); !strings.HasPrefix(a.Skipped, "sensitive") {
		t.Errorf("%+v", a)
	}
}

// A file swapped for a link to a denied file between the checks and the
// open is not read (#64).
func TestSwapAfterCheck(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	secret := filepath.Join(home, ".ssh", "config")
	must(t, os.MkdirAll(filepath.Dir(secret), 0o700))
	must(t, os.WriteFile(secret, []byte("Host private-host"), 0o600))
	t.Cleanup(func() { afterPathCheck = nil })

	t.Run("file", func(t *testing.T) {
		s, m := setup(t)
		proj := t.TempDir()
		p := filepath.Join(proj, "notes.txt")
		must(t, os.WriteFile(p, []byte("plain notes"), 0o600))
		afterPathCheck = func() {
			must(t, os.Remove(p))
			must(t, os.Symlink(secret, p))
		}
		a := reg(t, s, m.ID, p)
		if !strings.HasPrefix(a.Skipped, "sensitive location") || a.Size != nil {
			t.Errorf("%+v", a)
		}
		noBodies(t, s)
	})

	t.Run("parent directory", func(t *testing.T) {
		if runtime.GOOS != "linux" {
			t.Skip("needs /proc/self/fd")
		}
		s, m := setup(t)
		base := t.TempDir()
		dir := filepath.Join(base, "dir")
		must(t, os.MkdirAll(dir, 0o700))
		must(t, os.WriteFile(filepath.Join(dir, "config"), []byte("plain notes"), 0o600))
		afterPathCheck = func() {
			must(t, os.Rename(dir, dir+".old"))
			must(t, os.Symlink(filepath.Dir(secret), dir))
		}
		a := reg(t, s, m.ID, filepath.Join(dir, "config"))
		if !strings.HasPrefix(a.Skipped, "sensitive location") || a.Size != nil {
			t.Errorf("%+v", a)
		}
		noBodies(t, s)
	})

	t.Run("out of the project", func(t *testing.T) {
		if runtime.GOOS != "linux" {
			t.Skip("needs /proc/self/fd")
		}
		s, m := setup(t)
		proj, other := t.TempDir(), t.TempDir()
		must(t, os.MkdirAll(filepath.Join(proj, "d"), 0o700))
		must(t, os.WriteFile(filepath.Join(proj, "d", "a.txt"), []byte("in"), 0o600))
		must(t, os.WriteFile(filepath.Join(other, "a.txt"), []byte("out"), 0o600))
		_, err := s.Update(m.ID, 0, func(m *manifest.Manifest) error {
			m.Contexts = []manifest.Context{{Kind: "path", Key: proj}}
			return nil
		}, Op{})
		must(t, err)
		afterPathCheck = func() {
			must(t, os.Rename(filepath.Join(proj, "d"), filepath.Join(proj, "d.old")))
			must(t, os.Symlink(other, filepath.Join(proj, "d")))
		}
		a, err := s.RegisterArtifact(m.ID, ArtifactInput{Path: filepath.Join(proj, "d", "a.txt"), Confine: true}, Op{})
		must(t, err)
		if a.Skipped == "" || a.Size != nil {
			t.Errorf("%+v", a)
		}
		noBodies(t, s)
	})

	t.Run("no swap", func(t *testing.T) {
		afterPathCheck = nil
		s, m := setup(t)
		p := filepath.Join(t.TempDir(), "notes.txt")
		must(t, os.WriteFile(p, []byte("plain notes"), 0o600))
		if a := reg(t, s, m.ID, p); a.Skipped != "" || a.Size == nil {
			t.Errorf("%+v", a)
		}
	})
}
