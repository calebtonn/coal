package main

import (
	"encoding/json"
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
		if _, err := editSettings(p, testBin, "", true); err != nil {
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
	if _, err := editSettings(p, testBin, "", true); err != nil {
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
	if _, err := editSettings(p, testBin, "", false); err != nil {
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
	if _, err := editSettings(link, testBin, "", true); err != nil {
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
	if _, err := editSettings(dangling, testBin, "", true); err == nil {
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
	_, err := editSettings(p, testBin, "", true)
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
	if _, err := editSettings(p, testBin, "", false); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); !strings.Contains(string(b), `"oops"`) {
		t.Errorf("uninstall dropped the value:\n%s", b)
	}
}

// fakeCoal makes an executable file named coal in a new directory.
func fakeCoal(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "coal")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func hookEntries(t *testing.T, path, event string) []string {
	t.Helper()
	b, _ := os.ReadFile(path)
	var s struct {
		Hooks map[string][]struct {
			Hooks []struct{ Command string }
		}
	}
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, g := range s.Hooks[event] {
		for _, h := range g.Hooks {
			out = append(out, h.Command)
		}
	}
	return out
}

// Hooks that only look like COAL's are never touched: other programs, a
// different event argument, extra arguments, or a hook under another event.
func TestAdapterOnlyOwnHooks(t *testing.T) {
	p := filepath.Join(t.TempDir(), "settings.json")
	foreign := []string{"/usr/bin/coalesce hook stop", "notify coal hook stop", "coal hook session-end", "/x/coal hook stop --verbose"}
	body := `{"hooks":{"Stop":[{"hooks":[`
	for i, c := range foreign {
		if i > 0 {
			body += ","
		}
		body += `{"type":"command","command":"` + c + `"}`
	}
	body += `]}],"Notification":[{"hooks":[{"type":"command","command":"/x/coal hook stop"}]}]}}`
	writeSettings(t, p, body, 0o600)
	for _, install := range []bool{true, true, false} {
		if _, err := editSettings(p, testBin, "", install); err != nil {
			t.Fatal(err)
		}
	}
	got := strings.Join(hookEntries(t, p, "Stop"), "|")
	if got != strings.Join(foreign, "|") {
		t.Errorf("Stop hooks = %s", got)
	}
	if n := hookEntries(t, p, "Notification"); len(n) != 1 {
		t.Errorf("Notification hooks = %v", n)
	}
}

func stripOwnerKey(t *testing.T, path string) {
	t.Helper()
	b, _ := os.ReadFile(path)
	if !strings.Contains(string(b), ownerKey) {
		t.Fatal("no marker to strip")
	}
	b = []byte(strings.ReplaceAll(string(b), "\"_coal\": true", "\"x\": 1"))
	b = []byte(strings.ReplaceAll(string(b), " "+commandMarker, ""))
	os.WriteFile(path, b, 0o600)
}

// #88113: Claude Code drops unknown keys when it rewrites settings.json.
// With the marker gone, install still replaces the old entries and uninstall
// still removes them.
func TestAdapterWithoutMarker(t *testing.T) {
	bin := fakeCoal(t)
	p := filepath.Join(t.TempDir(), "settings.json")
	if _, err := editSettings(p, bin, "", true); err != nil {
		t.Fatal(err)
	}
	stripOwnerKey(t, p)
	if _, err := editSettings(p, bin, "/some home", true); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	if n := strings.Count(string(b), " hook "); n != 5 {
		t.Fatalf("after reinstall %d coal hooks, want 5:\n%s", n, b)
	}
	stripOwnerKey(t, p)
	if _, err := editSettings(p, bin, "", false); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); strings.Contains(string(b), " hook ") {
		t.Errorf("uninstall left hooks:\n%s", b)
	}
}

// Old-path hooks: the same binary by another path and a binary that is gone
// are replaced; a different existing coal is kept with a warning.
func TestAdapterOldPaths(t *testing.T) {
	bin := fakeCoal(t)
	link := filepath.Join(t.TempDir(), "coal")
	if err := os.Symlink(bin, link); err != nil {
		t.Skip(err)
	}
	other := fakeCoal(t)
	gone := filepath.Join(t.TempDir(), "missing", "coal")

	p := filepath.Join(t.TempDir(), "settings.json")
	body := `{"hooks":{"Stop":[{"hooks":[` +
		`{"type":"command","command":"` + link + ` hook stop"},` +
		`{"type":"command","command":"` + gone + ` hook stop"},` +
		`{"type":"command","command":"` + other + ` hook stop"}]}]}}`
	writeSettings(t, p, body, 0o600)

	warnings, err := editSettings(p, bin, "", true)
	if err != nil {
		t.Fatal(err)
	}
	cmds := hookEntries(t, p, "Stop")
	var haveOther, haveNew int
	for _, c := range cmds {
		if strings.Contains(c, link) || strings.Contains(c, gone) {
			t.Errorf("old entry kept: %s", c)
		}
		if strings.HasPrefix(c, other+" ") {
			haveOther++
		}
		if strings.HasPrefix(c, bin+" ") {
			haveNew++
		}
	}
	if haveOther != 1 || haveNew != 1 || len(cmds) != 2 {
		t.Errorf("Stop commands = %v", cmds)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], other) || !strings.Contains(warnings[0], "adapter uninstall claude-code") {
		t.Errorf("warnings = %q", warnings)
	}

	// Uninstall with bin keeps the other coal's hook too, and warns again.
	warnings, err = editSettings(p, bin, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if cmds := hookEntries(t, p, "Stop"); len(cmds) != 1 || !strings.HasPrefix(cmds[0], other+" ") || len(warnings) != 1 {
		t.Errorf("after uninstall: %v, warnings %q", cmds, warnings)
	}
}

func TestCoalHookProgram(t *testing.T) {
	h := func(c string) any { return map[string]any{"command": c} }
	for _, c := range []string{
		"/opt/coal/bin/coal hook stop",
		"COAL_HOME=/x /opt/coal/bin/coal hook stop",
		"COAL_HOME='/a b' '/Users/me/My Tools/coal' hook stop",
		"A=1 B=2 coal hook stop",
		"/opt/coal/bin/coal hook stop # coal-managed",
		"COAL_HOME=/x /opt/coal/bin/coal hook stop # anything",
		"/opt/coal/bin/coal hook stop || exit 1",
		"COAL_HOME=/x /opt/coal/bin/coal hook stop || exit 1 # coal-managed",
	} {
		if _, ok := coalHookProgram(h(c), "Stop", ""); !ok {
			t.Errorf("%q not matched", c)
		}
	}
	for _, c := range []string{"/bin/coalx hook stop", "coal hook stop extra", "coal hook session-end", "coal hook", "coal stop", "echo coal hook stop", "'coal hook stop", "coal hook stop || exit 2", "coal hook stop || true", "coal hook stop extra || exit 1"} {
		if _, ok := coalHookProgram(h(c), "Stop", ""); ok {
			t.Errorf("%q matched", c)
		}
	}
	if _, ok := coalHookProgram(h("coal hook stop"), "Notification", ""); ok {
		t.Error("matched under a different event")
	}
}

// The hook path is the PATH entry when it is the running binary, and is not
// symlink-resolved.
func TestPickBinary(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "versions", "1.2", "coal")
	os.MkdirAll(filepath.Dir(exe), 0o755)
	os.WriteFile(exe, []byte("x"), 0o755)
	link := filepath.Join(dir, "bin", "coal")
	os.MkdirAll(filepath.Dir(link), 0o755)
	if err := os.Symlink(exe, link); err != nil {
		t.Skip(err)
	}
	if got := pickBinary(exe, link); got != link {
		t.Errorf("got %s, want the PATH entry %s", got, link)
	}
	if got := pickBinary(exe, ""); got != exe {
		t.Errorf("no PATH entry: got %s", got)
	}
	if got := pickBinary(exe, fakeCoal(t)); got != exe {
		t.Errorf("different coal on PATH: got %s", got)
	}
}

// #61: numbers and HTML characters survive the round trip.
func TestAdapterRoundTripValues(t *testing.T) {
	p := filepath.Join(t.TempDir(), "settings.json")
	writeSettings(t, p, `{"big":12345678901234567890,"f":1.50,"cmd":"a && b <c>"}`, 0o600)
	if _, err := editSettings(p, testBin, "", true); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	for _, want := range []string{"12345678901234567890", "1.50", "a && b <c>"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("%q changed:\n%s", want, b)
		}
	}
}

// Trailing data and non-object values are errors; the file is not touched and
// no .bak is made.
func TestAdapterRejectsBadJSON(t *testing.T) {
	for name, body := range map[string]string{
		"trailing junk": "{\"env\":{\"K\":\"v\"}} junk\n",
		"second object": "{\"a\":1}\n{\"b\":2}\n",
		"null":          "null\n",
		"array":         "[1,2]\n",
		"string":        "\"x\"\n",
		"number":        "7\n",
	} {
		p := filepath.Join(t.TempDir(), "settings.json")
		writeSettings(t, p, body, 0o600)
		for _, install := range []bool{true, false} {
			if _, err := editSettings(p, testBin, "", install); err == nil {
				t.Errorf("%s: install=%v accepted", name, install)
			}
		}
		if b, _ := os.ReadFile(p); string(b) != body {
			t.Errorf("%s: file changed to %q", name, b)
		}
		if _, err := os.Stat(p + ".bak"); err == nil {
			t.Errorf("%s: .bak written", name)
		}
	}
}
