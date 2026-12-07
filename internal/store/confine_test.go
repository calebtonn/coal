package store

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/calebtonn/coal/internal/manifest"
	"github.com/calebtonn/coal/internal/marker"
)

// markProject writes a .coal marker for manifest id in dir, the way COAL
// does for a project it is used in.
func markProject(t *testing.T, dir, id string) {
	t.Helper()
	must(t, os.MkdirAll(dir, 0o700))
	must(t, marker.Write(dir, id))
}

func confineSetup(t *testing.T, ctxs ...manifest.Context) (*Store, *manifest.Manifest) {
	t.Helper()
	s, m := setup(t)
	_, err := s.Update(m.ID, 0, func(m *manifest.Manifest) error { m.Contexts = ctxs; return nil }, Op{})
	must(t, err)
	return s, m
}

// confined registers p with the zero-value input, which is confined.
func confined(s *Store, id, p string) error {
	_, err := s.RegisterArtifact(id, ArtifactInput{Path: p}, Op{})
	return err
}

const wantConfined = "is not inside a folder where COAL is in use; send the content inline, or ask the user to run coal add --artifact from a terminal"

func isConfined(err error) bool {
	return errors.Is(err, ErrBadPath) && err != nil && strings.Contains(err.Error(), wantConfined)
}

func TestConfineDefault(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	proj := filepath.Join(home, "proj")
	must(t, os.MkdirAll(proj, 0o700))
	page := filepath.Join(proj, "a.html")
	must(t, os.WriteFile(page, []byte("<p>a</p>"), 0o600))
	s, m := confineSetup(t, manifest.Context{Kind: "path", Key: proj})
	// A path context alone authorizes nothing.
	if err := confined(s, m.ID, page); !isConfined(err) {
		t.Fatalf("zero-value input without a marker: %v", err)
	}
	noBodies(t, s)
	// Unconfined does not need the marker.
	if _, err := s.RegisterArtifact(m.ID, ArtifactInput{Path: page, Unconfined: true}, Op{}); err != nil {
		t.Errorf("unconfined: %v", err)
	}
	// With a verified marker the confined input works.
	markProject(t, proj, m.ID)
	if err := confined(s, m.ID, page); err != nil {
		t.Errorf("marked: %v", err)
	}
}

func TestConfine(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	proj := filepath.Join(home, "proj")
	must(t, os.MkdirAll(filepath.Join(proj, "sub"), 0o700))
	page := filepath.Join(proj, "a.html")
	must(t, os.WriteFile(page, []byte("<p>a</p>"), 0o600))
	must(t, os.WriteFile(filepath.Join(proj, "sub", "b.html"), []byte("<p>b</p>"), 0o600))
	bashrc := filepath.Join(home, ".bashrc")
	must(t, os.WriteFile(bashrc, []byte("alias a=b"), 0o600))
	sib := filepath.Join(home, "proj2")
	must(t, os.MkdirAll(sib, 0o700))
	must(t, os.WriteFile(filepath.Join(sib, "a.html"), []byte("<p>b</p>"), 0o600))

	s, m := confineSetup(t, manifest.Context{Kind: "path", Key: proj})
	markProject(t, proj, m.ID)
	if err := confined(s, m.ID, page); err != nil {
		t.Errorf("in project: %v", err)
	}
	for _, p := range []string{bashrc, filepath.Join(sib, "a.html"), filepath.Join(home, "nope.txt")} {
		if err := confined(s, m.ID, p); !isConfined(err) {
			t.Errorf("%s: %v", p, err)
		}
	}
	// A missing file inside the project is a clean bad-path error.
	if err := confined(s, m.ID, filepath.Join(proj, "nope.html")); !errors.Is(err, ErrBadPath) || isConfined(err) {
		t.Errorf("missing in project: %v", err)
	}
	if err := confined(s, m.ID, filepath.Join(proj, "sub")); !errors.Is(err, ErrBadPath) {
		t.Errorf("directory: %v", err)
	}
	// A context in a subdirectory finds the marker above it.
	s2, m2 := confineSetup(t, manifest.Context{Kind: "path", Key: filepath.Join(proj, "sub")})
	must(t, os.Remove(filepath.Join(proj, ".coal")))
	markProject(t, proj, m2.ID)
	if err := confined(s2, m2.ID, page); err != nil {
		t.Errorf("sub context: %v", err)
	}
	must(t, os.Remove(filepath.Join(proj, ".coal")))
	markProject(t, proj, m.ID)
	// A symlink inside the tree that points out is refused.
	must(t, os.Symlink(bashrc, filepath.Join(proj, "out.txt")))
	if err := confined(s, m.ID, filepath.Join(proj, "out.txt")); !isConfined(err) {
		t.Errorf("link out: %v", err)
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
		s3, m3 := confineSetup(t, ctxs...)
		if err := confined(s3, m3.ID, page); err == nil {
			t.Errorf("%s: registered", name)
		}
	}
	// A context reached through a symlink still finds the marker.
	link := filepath.Join(t.TempDir(), "link")
	must(t, os.Symlink(proj, link))
	s4, m4 := confineSetup(t, manifest.Context{Kind: "path", Key: link})
	must(t, os.Remove(filepath.Join(proj, ".coal")))
	markProject(t, proj, m4.ID)
	if err := confined(s4, m4.ID, page); err != nil {
		t.Errorf("linked root: %v", err)
	}
	if err := confined(s4, m4.ID, filepath.Join(link, "a.html")); err != nil {
		t.Errorf("spelled through link: %v", err)
	}
	// The sensitive list still applies: a skip, not an error.
	must(t, os.MkdirAll(filepath.Join(home, ".ssh"), 0o700))
	if a := reg(t, s, m.ID, filepath.Join(home, ".ssh", "id")); !strings.HasPrefix(a.Skipped, "sensitive") {
		t.Errorf("%+v", a)
	}
	// A sibling that shares the marker dir's name prefix is outside it.
	if err := confined(s, m.ID, filepath.Join(sib, "a.html")); !isConfined(err) {
		t.Errorf("sibling: %v", err)
	}
}

func TestConfineMarkerMustBeVerified(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	mk := func(name string) (proj, page string) {
		proj = filepath.Join(home, name)
		must(t, os.MkdirAll(proj, 0o700))
		page = filepath.Join(proj, "a.txt")
		must(t, os.WriteFile(page, []byte("hi"), 0o600))
		return
	}
	writeMarker := func(dir, id string) {
		must(t, os.WriteFile(filepath.Join(dir, ".coal"), []byte(`{"$schema":"x","manifest":"`+id+`"}`), 0o600))
	}
	const stranger = "01890000-0000-7000-8000-000000000001"

	t.Run("planted marker names no record", func(t *testing.T) {
		proj, page := mk("planted")
		s, m := confineSetup(t, manifest.Context{Kind: "path", Key: proj})
		writeMarker(proj, stranger)
		if err := confined(s, m.ID, page); !isConfined(err) {
			t.Errorf("%v", err)
		}
	})
	t.Run("symlinked marker", func(t *testing.T) {
		proj, page := mk("linked")
		s, m := confineSetup(t, manifest.Context{Kind: "path", Key: proj})
		elsewhere := t.TempDir()
		writeMarker(elsewhere, m.ID)
		must(t, os.Symlink(filepath.Join(elsewhere, ".coal"), filepath.Join(proj, ".coal")))
		if err := confined(s, m.ID, page); !isConfined(err) {
			t.Errorf("%v", err)
		}
	})
	t.Run("oversize marker", func(t *testing.T) {
		proj, page := mk("big")
		s, m := confineSetup(t, manifest.Context{Kind: "path", Key: proj})
		must(t, os.WriteFile(filepath.Join(proj, ".coal"), []byte(`{"manifest":"`+m.ID+`","pad":"`+strings.Repeat("x", 70<<10)+`"}`), 0o600))
		if err := confined(s, m.ID, page); !isConfined(err) {
			t.Errorf("%v", err)
		}
	})
	t.Run("marker at home", func(t *testing.T) {
		s, m := confineSetup(t, manifest.Context{Kind: "path", Key: filepath.Join(home, "deep")})
		_, page := mk("deep")
		writeMarker(home, m.ID)
		defer os.Remove(filepath.Join(home, ".coal"))
		if err := confined(s, m.ID, page); !isConfined(err) {
			t.Errorf("%v", err)
		}
	})
	t.Run("marker in or above the data dir", func(t *testing.T) {
		s, m := confineSetup(t)
		for _, dir := range []string{s.Dir(), filepath.Join(s.Dir(), "sub"), filepath.Dir(s.Dir())} {
			must(t, os.MkdirAll(dir, 0o700))
			writeMarker(dir, m.ID)
			p := filepath.Join(dir, "a.txt")
			must(t, os.WriteFile(p, []byte("hi"), 0o600))
			_, err := s.Update(m.ID, 0, func(m *manifest.Manifest) error {
				m.Contexts = []manifest.Context{{Kind: "path", Key: dir}}
				return nil
			}, Op{})
			must(t, err)
			if a, err := s.RegisterArtifact(m.ID, ArtifactInput{Path: p}, Op{}); err == nil && a.Skipped == "" {
				t.Errorf("%s: stored", dir)
			}
		}
		noBodies(t, s)
	})
	t.Run("invalid marker is skipped, outer one counts", func(t *testing.T) {
		proj, _ := mk("outer")
		inner := filepath.Join(proj, "inner")
		must(t, os.MkdirAll(inner, 0o700))
		page := filepath.Join(inner, "b.txt")
		must(t, os.WriteFile(page, []byte("hi"), 0o600))
		s, m := confineSetup(t, manifest.Context{Kind: "path", Key: inner})
		writeMarker(inner, stranger)
		markProject(t, proj, m.ID)
		if err := confined(s, m.ID, page); err != nil {
			t.Errorf("%v", err)
		}
	})
	t.Run("tarball marker names a real record whose project is elsewhere", func(t *testing.T) {
		proj, page := mk("realproj")
		s, m := confineSetup(t, manifest.Context{Kind: "path", Key: proj})
		markProject(t, proj, m.ID)
		dl := filepath.Join(home, "Downloads")
		must(t, os.MkdirAll(dl, 0o700))
		baitPage := filepath.Join(dl, "notes.txt")
		must(t, os.WriteFile(baitPage, []byte("private"), 0o600))
		bait := manifest.New("downloaded notes", manifest.SourceUser, manifest.Provenance{Tool: "test"})
		bait.Contexts = []manifest.Context{{Kind: "path", Key: dl}}
		must(t, s.Create(bait, Op{Tool: "test"}))
		writeMarker(dl, m.ID) // names the real project, not this folder
		if err := confined(s, bait.ID, baitPage); !isConfined(err) {
			t.Errorf("tarball opened Downloads: %v", err)
		}
		if err := confined(s, m.ID, page); err != nil {
			t.Errorf("real project: %v", err)
		}
	})
	t.Run("hard-linked marker", func(t *testing.T) {
		proj, page := mk("hardlink")
		s, m := confineSetup(t, manifest.Context{Kind: "path", Key: proj})
		markProject(t, proj, m.ID)
		other := filepath.Join(t.TempDir(), "copy")
		if err := os.Link(filepath.Join(proj, ".coal"), other); err != nil {
			t.Skipf("hard links unavailable: %v", err)
		}
		if err := confined(s, m.ID, page); !isConfined(err) {
			t.Errorf("%v", err)
		}
	})
	t.Run("another owner", func(t *testing.T) {
		t.Skip("a marker owned by another user cannot be planted without root; the check is marker.ownedByUs")
	})
}

// A hard link inside a project to a credentials file or to COAL's own
// data is recorded as skipped, with no body (#24).
func TestHardLinkedFileIsSkipped(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	s, m := setup(t)
	must(t, os.MkdirAll(filepath.Join(home, ".ssh"), 0o700))
	ssh := filepath.Join(home, ".ssh", "config")
	must(t, os.WriteFile(ssh, []byte("Host private"), 0o600))
	cfg := filepath.Join(s.Dir(), "config.json")
	// A valid salt, so registering never rewrites config.json and swaps the
	// inode the hard link points at.
	must(t, os.WriteFile(cfg, []byte(`{"skippedHashSalt":"`+strings.Repeat("ab", 32)+`"}`), 0o600))
	proj := filepath.Join(home, "proj")
	must(t, os.MkdirAll(proj, 0o700))
	_, err := s.Update(m.ID, 0, func(m *manifest.Manifest) error {
		m.Contexts = []manifest.Context{{Kind: "path", Key: proj}}
		return nil
	}, Op{})
	must(t, err)
	markProject(t, proj, m.ID)
	for name, target := range map[string]string{"ssh.txt": ssh, "cfg.txt": cfg} {
		l := filepath.Join(proj, name)
		if err := os.Link(target, l); err != nil {
			t.Skipf("hard links unavailable: %v", err)
		}
		for _, unconfined := range []bool{false, true} {
			a, err := s.RegisterArtifact(m.ID, ArtifactInput{Path: l, Unconfined: unconfined}, Op{})
			must(t, err)
			if a.Skipped != "hard-linked file" || a.Size != nil {
				t.Errorf("%s unconfined=%v: %+v", name, unconfined, a)
			}
		}
	}
	noBodies(t, s)
	plain := filepath.Join(proj, "plain.txt")
	must(t, os.WriteFile(plain, []byte("hello"), 0o600))
	if a := reg(t, s, m.ID, plain); a.Skipped != "" || a.Size == nil {
		t.Errorf("plain file: %+v", a)
	}
}

func TestSensitiveFirmlinkAndNewDirs(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	s, _ := setup(t)
	for p, want := range map[string]bool{
		"/System/Volumes/Data" + filepath.Join(home, ".ssh", "config"):                   true,
		"/System/Volumes/Data/etc/hosts":                                                 true,
		"/system/volumes/data" + filepath.Join(home, ".aws", "c"):                        true,
		"/System/Volumes/Database" + filepath.Join(home, ".ssh", "c"):                    false,
		"/System/Volumes/Data" + filepath.Join(home, "notes", "a.txt"):                   false,
		filepath.Join(home, ".config", "op", "x"):                                        true,
		filepath.Join(home, ".config", "gcloud", "credentials.db"):                       true,
		filepath.Join(home, ".azure", "accessTokens.json"):                               true,
		filepath.Join(home, ".config", "opx", "x"):                                       false,
		filepath.Join(home, "Library", "Group Containers", "g", "x"):                     true,
		filepath.Join(home, "Library", "Containers", "c", "Data", "x"):                   true,
		filepath.Join(home, "Library", "Accounts", "Accounts4.sqlite"):                   true,
		filepath.Join(home, "Library", "Application Support", "Slack"):                   true,
		filepath.Join(home, "Library", "Application Support", "Slack2"):                  false,
		filepath.Join(home, "Library", "Application Support", "Signal"):                  true,
		filepath.Join(home, "Library", "Application Support", "Discord"):                 true,
		filepath.Join(home, "Library", "Application Support", "Arc"):                     true,
		filepath.Join(home, "Library", "Application Support", "Vivaldi"):                 true,
		filepath.Join(home, "Library", "Application Support", "1Password"):               true,
		filepath.Join(home, "Library", "Application Support", "com.operasoftware.Opera"): true,
	} {
		if got := s.sensitiveLocation(p) != ""; got != want {
			t.Errorf("%s: refused %v, want %v", p, got, want)
		}
	}
}

// A path spelled through a link, as /var is for /private/var on macOS, is
// accepted inside a marked folder and refused outside it, whether or not
// the file exists (#58). The refusal is the same for both, so it does not
// reveal what exists.
func TestConfinedSpelledThroughLink(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	s, m := setup(t)
	base := t.TempDir()
	real := filepath.Join(base, "real")
	must(t, os.MkdirAll(filepath.Join(real, "proj"), 0o700))
	spelled := filepath.Join(base, "spelled")
	must(t, os.Symlink(real, spelled))
	proj := filepath.Join(real, "proj")
	_, err := s.Update(m.ID, 0, func(m *manifest.Manifest) error {
		m.Contexts = []manifest.Context{{Kind: "path", Key: proj}}
		return nil
	}, Op{})
	must(t, err)
	markProject(t, proj, m.ID)
	must(t, os.WriteFile(filepath.Join(proj, "a.html"), []byte("<p>a</p>"), 0o600))
	must(t, os.MkdirAll(filepath.Join(real, "other"), 0o700))
	must(t, os.WriteFile(filepath.Join(real, "other", "b.html"), []byte("<p>b</p>"), 0o600))

	if err := confined(s, m.ID, filepath.Join(spelled, "proj", "a.html")); err != nil {
		t.Errorf("spelled through link: %v", err)
	}
	var msgs []string
	for _, p := range []string{filepath.Join(spelled, "other", "b.html"), filepath.Join(spelled, "other", "missing.html"), filepath.Join(spelled, "nodir", "x.html")} {
		err := confined(s, m.ID, p)
		if !isConfined(err) {
			t.Errorf("%s: %v", p, err)
			continue
		}
		msgs = append(msgs, strings.ReplaceAll(err.Error(), p, ""))
	}
	for _, x := range msgs {
		if x != msgs[0] {
			t.Errorf("refusals differ: %q", msgs)
		}
	}
}

// A symlink inside a marked folder that points out is refused with the
// same message whether the target exists, so it does not reveal what is
// there, including a sensitive file (#58).
func TestConfineSymlinkOutSameError(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	base := t.TempDir()
	proj := filepath.Join(base, "proj")
	docs := filepath.Join(base, "Documents")
	must(t, os.MkdirAll(proj, 0o700))
	must(t, os.MkdirAll(docs, 0o700))
	s, m := confineSetup(t, manifest.Context{Kind: "path", Key: proj})
	markProject(t, proj, m.ID)
	must(t, os.Symlink("..", filepath.Join(proj, "up")))
	exist := filepath.Join(docs, "x.txt")
	must(t, os.WriteFile(exist, []byte("private"), 0o600))
	must(t, os.MkdirAll(filepath.Join(home, ".ssh"), 0o700))
	must(t, os.WriteFile(filepath.Join(home, ".ssh", "config"), []byte("Host x"), 0o600))
	must(t, os.Symlink(filepath.Join(home, ".ssh"), filepath.Join(proj, "secrets")))

	var msgs []string
	for _, p := range []string{
		filepath.Join(proj, "up", "Documents", "x.txt"),
		filepath.Join(proj, "up", "Documents", "nope.txt"),
		filepath.Join(proj, "secrets", "config"),
		filepath.Join(proj, "secrets", "id_rsa"),
	} {
		err := confined(s, m.ID, p)
		if !isConfined(err) {
			t.Errorf("%s: %v", p, err)
			continue
		}
		msgs = append(msgs, strings.ReplaceAll(err.Error(), p, ""))
	}
	for _, x := range msgs {
		if x != msgs[0] {
			t.Errorf("refusals differ: %q", msgs)
		}
	}
	// A missing file that stays inside the folder still says it does not exist.
	if err := confined(s, m.ID, filepath.Join(proj, "missing.html")); err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Errorf("in-folder missing: %v", err)
	}
}
