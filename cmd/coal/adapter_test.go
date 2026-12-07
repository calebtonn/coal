package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testBin = "/opt/coal/bin/coal"

func writeSettings(t *testing.T, path, body string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
	os.Chmod(path, mode)
}

func modeOf(t *testing.T, path string) os.FileMode {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return fi.Mode().Perm()
}

// #53: the .bak is never looser than the file it copies, and what the
// adapter creates is private.
func TestAdapterModes(t *testing.T) {
	for _, mode := range []os.FileMode{0o600, 0o644} {
		p := filepath.Join(t.TempDir(), "settings.json")
		writeSettings(t, p, `{"env":{"ANTHROPIC_API_KEY":"x"}}`, mode)
		if err := editSettings(p, testBin, "", true); err != nil {
			t.Fatal(err)
		}
		if got := modeOf(t, p); got != mode {
			t.Errorf("settings mode %v, want %v", got, mode)
		}
		if got := modeOf(t, p+".bak"); got != mode {
			t.Errorf(".bak mode %v, want %v", got, mode)
		}
	}

	// A missing file in missing directories: 0700 dirs, 0600 file.
	base := t.TempDir()
	p := filepath.Join(base, "a", "b", "settings.json")
	if err := editSettings(p, testBin, "", true); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"a", "a/b"} {
		if got := modeOf(t, filepath.Join(base, d)); got&0o077 != 0 {
			t.Errorf("%s created with mode %v", d, got)
		}
	}
	if got := modeOf(t, p); got != 0o600 {
		t.Errorf("new settings mode %v", got)
	}
	// An existing parent keeps its mode.
	os.Chmod(filepath.Join(base, "a"), 0o755)
	if err := editSettings(p, testBin, "", false); err != nil {
		t.Fatal(err)
	}
	if got := modeOf(t, filepath.Join(base, "a")); got != 0o755 {
		t.Errorf("existing dir changed to %v", got)
	}
}

// #61: a symlinked settings file is edited where it points and stays a link.
func TestAdapterSymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "dotfiles", "settings.json")
	os.MkdirAll(filepath.Dir(target), 0o700)
	writeSettings(t, target, `{"model":"opus"}`, 0o600)
	link := filepath.Join(dir, "link.json")
	if err := os.Symlink(target, link); err != nil {
		t.Skip(err)
	}
	if err := editSettings(link, testBin, "", true); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Lstat(link); fi.Mode()&os.ModeSymlink == 0 {
		t.Error("the symlink was replaced by a regular file")
	}
	b, _ := os.ReadFile(target)
	if !strings.Contains(string(b), "hook session-start") || !strings.Contains(string(b), `"model": "opus"`) {
		t.Errorf("target not edited:\n%s", b)
	}
	if _, err := os.Stat(target + ".bak"); err != nil {
		t.Error("the .bak should sit beside the target:", err)
	}

	// A dangling link is an error and is left alone.
	dangling := filepath.Join(dir, "dangling.json")
	os.Symlink(filepath.Join(dir, "missing.json"), dangling)
	if err := editSettings(dangling, testBin, "", true); err == nil {
		t.Error("dangling symlink was accepted")
	}
	if fi, _ := os.Lstat(dangling); fi.Mode()&os.ModeSymlink == 0 {
		t.Error("the dangling link was replaced")
	}
}

// #61: an event value that is not an array is an error and the file is
// untouched; install does not drop it.
func TestAdapterNonArrayEvent(t *testing.T) {
	p := filepath.Join(t.TempDir(), "settings.json")
	body := "{\"hooks\":{\"Stop\":\"oops\"}}\n"
	writeSettings(t, p, body, 0o600)
	err := editSettings(p, testBin, "", true)
	if err == nil || !strings.Contains(err.Error(), "hooks.Stop") {
		t.Fatalf("err = %v", err)
	}
	if b, _ := os.ReadFile(p); string(b) != body {
		t.Errorf("file changed:\n%s", b)
	}
	if _, err := os.Stat(p + ".bak"); err == nil {
		t.Error(".bak written for a failed install")
	}
	// Uninstall leaves it as it was.
	if err := editSettings(p, testBin, "", false); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); !strings.Contains(string(b), `"oops"`) {
		t.Errorf("uninstall dropped the value:\n%s", b)
	}
}

// #61: only COAL's own entries are removed. Another tool's `coal` binary
// keeps its hooks, and a moved COAL binary is still found by its marker.
func TestAdapterOnlyOwnHooks(t *testing.T) {
	p := filepath.Join(t.TempDir(), "settings.json")
	writeSettings(t, p, `{"hooks":{"Stop":[{"hooks":[
	  {"type":"command","command":"/usr/bin/coal hook stop"},
	  {"type":"command","command":"/other/place/coal hook stop"},
	  {"type":"command","command":"coal hook stop"}]}]}}`, 0o600)
	if err := editSettings(p, "/place/coal", "", true); err != nil {
		t.Fatal(err)
	}
	if err := editSettings(p, "/moved/coal", "", true); err != nil { // old marked entries replaced
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	s := string(b)
	for _, keep := range []string{"/usr/bin/coal hook stop", "/other/place/coal hook stop", `"coal hook stop"`} {
		if !strings.Contains(s, keep) {
			t.Errorf("foreign hook %q lost:\n%s", keep, s)
		}
	}
	if strings.Contains(s, "\"/place/coal hook") {
		t.Errorf("stale COAL entry kept:\n%s", s)
	}
	if err := editSettings(p, "/moved/coal", "", false); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(p)
	if n := strings.Count(string(b), " hook stop"); n != 3 {
		t.Errorf("after uninstall %d stop hooks remain, want the 3 foreign ones:\n%s", n, b)
	}
	if strings.Contains(string(b), ownerKey) {
		t.Errorf("COAL entries remain:\n%s", b)
	}
}

// #61: an entry written before the marker existed is ours only when it
// runs this exact binary.
func TestIsOursLegacy(t *testing.T) {
	h := func(c string) any { return map[string]any{"command": c} }
	if !isOurs(h("/opt/coal/bin/coal hook stop"), testBin) || !isOurs(h("COAL_HOME=/x /opt/coal/bin/coal hook stop"), testBin) {
		t.Error("exact binary not matched")
	}
	for _, c := range []string{"/bin/coal hook stop", "/x/opt/coal/bin/coal hook stop", "coal hook stop", "/opt/coal/bin/coal hook other"} {
		if isOurs(h(c), testBin) {
			t.Errorf("%q matched", c)
		}
	}
}

// #61: numbers and HTML characters survive the round trip.
func TestAdapterRoundTripValues(t *testing.T) {
	p := filepath.Join(t.TempDir(), "settings.json")
	writeSettings(t, p, `{"big":12345678901234567890,"f":1.50,"cmd":"a && b <c>"}`, 0o600)
	if err := editSettings(p, testBin, "", true); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	for _, want := range []string{"12345678901234567890", "1.50", "a && b <c>"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("%q changed:\n%s", want, b)
		}
	}
}
