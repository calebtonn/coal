package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/calebtonn/coal/internal/metrics"
)

// hookJSON runs coal hook <name> with an inline payload and returns stdout.
func hookJSON(t *testing.T, home, name, payload string) string {
	t.Helper()
	var out bytes.Buffer
	root := rootCmd()
	root.SetIn(strings.NewReader(payload))
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{"--home", home, "hook", name})
	if err := root.Execute(); err != nil {
		t.Fatalf("hook %s: %v", name, err)
	}
	return out.String()
}

func startPayload(session, project, source string) string {
	return `{"session_id":"` + session + `","cwd":"` + project + `","hook_event_name":"SessionStart","source":"` + source + `","model":"claude-opus-5-5"}`
}

func promptPayload(session, project, prompt string) string {
	return `{"session_id":"` + session + `","cwd":"` + project + `","hook_event_name":"UserPromptSubmit","prompt":"` + prompt + `"}`
}

// resume_shown counts startup, resume and fork, not compact, clear or an
// unknown source; the resume line is printed for all of them (#21).
func TestResumeShownCountsOnlyStartupAndResume(t *testing.T) {
	base, _ := filepath.EvalSymlinks(t.TempDir())
	t.Setenv("HOME", filepath.Join(base, "home"))
	home, project := filepath.Join(base, "coal"), filepath.Join(base, "budget")
	os.MkdirAll(filepath.Join(project, ".git"), 0o755)
	os.WriteFile(filepath.Join(project, "budget.html"), []byte("<h1>Budget</h1>"), 0o644)
	for _, s := range []struct{ name, file string }{
		{"session-start", "session-start.json"},
		{"user-prompt-submit", "user-prompt-submit.json"},
		{"post-tool-use", "post-tool-use-write.json"},
		{"stop", "stop.json"},
		{"session-end", "session-end.json"},
	} {
		hook(t, home, project, s.name, s.file)
	}

	const two, three = "8d2a4f3b-6c5e-4f90-8b12-3c4d5e6f7a81", "9e3b5a4c-7d6f-4aa1-9c23-4d5e6f7a8b92"
	counts := func() map[string]int {
		sm, err := metrics.Summarize(home, time.Time{})
		if err != nil {
			t.Fatal(err)
		}
		return sm.Counts
	}
	for i, c := range []struct {
		source string
		shown  int
	}{{"startup", 1}, {"compact", 1}, {"clear", 1}, {"", 1}, {"resume", 2}, {"fork", 3}} {
		out := hookJSON(t, home, "session-start", startPayload(two, project, c.source))
		if !strings.Contains(out, "COAL:") {
			t.Errorf("case %d (%q): no resume output: %q", i, c.source, out)
		}
		if got := counts()[metrics.ResumeShown]; got != c.shown {
			t.Errorf("case %d (%q): resume_shown %d, want %d", i, c.source, got, c.shown)
		}
	}

	// The issue's scenario through the hook path: sessions two and three
	// start with a recorded manifest and write nothing; three continues.
	hookJSON(t, home, "user-prompt-submit", promptPayload(two, project, "What does the footer do in this page?"))
	hookJSON(t, home, "stop", `{"session_id":"`+two+`","cwd":"`+project+`","hook_event_name":"Stop"}`)
	hookJSON(t, home, "session-start", startPayload(three, project, "startup"))
	hookJSON(t, home, "user-prompt-submit", promptPayload(three, project, "continue"))
	hookJSON(t, home, "stop", `{"session_id":"`+three+`","cwd":"`+project+`","hook_event_name":"Stop"}`)
	c := counts()
	if c[metrics.SessionAttached] != 2 || c[metrics.ResumeActed] != 1 || c[metrics.ManifestCreated] != 1 {
		t.Errorf("counts: %+v", c)
	}
}

// A fork is a new session that continues earlier work: it counts as
// shown, so acted never exceeds shown (#21).
func TestForkCountsShownAndActed(t *testing.T) {
	base, _ := filepath.EvalSymlinks(t.TempDir())
	t.Setenv("HOME", filepath.Join(base, "home"))
	home, project := filepath.Join(base, "coal"), filepath.Join(base, "budget")
	os.MkdirAll(filepath.Join(project, ".git"), 0o755)
	os.WriteFile(filepath.Join(project, "budget.html"), []byte("<h1>Budget</h1>"), 0o644)
	for _, s := range []struct{ name, file string }{
		{"session-start", "session-start.json"},
		{"user-prompt-submit", "user-prompt-submit.json"},
		{"post-tool-use", "post-tool-use-write.json"},
		{"stop", "stop.json"},
		{"session-end", "session-end.json"},
	} {
		hook(t, home, project, s.name, s.file)
	}
	counts := func() map[string]int {
		sm, err := metrics.Summarize(home, time.Time{})
		if err != nil {
			t.Fatal(err)
		}
		return sm.Counts
	}
	before := counts()

	const forked = "a14c6b5d-8e70-4bb2-8d34-5e6f7a8b9ca3"
	hookJSON(t, home, "session-start", startPayload(forked, project, "fork"))
	hookJSON(t, home, "user-prompt-submit", promptPayload(forked, project, "continue"))
	hookJSON(t, home, "stop", `{"session_id":"`+forked+`","cwd":"`+project+`","hook_event_name":"Stop"}`)

	after := counts()
	if d := after[metrics.ResumeShown] - before[metrics.ResumeShown]; d != 1 {
		t.Errorf("resume_shown went up by %d, want 1", d)
	}
	if d := after[metrics.ResumeActed] - before[metrics.ResumeActed]; d != 1 {
		t.Errorf("resume_acted went up by %d, want 1", d)
	}
	if after[metrics.ResumeActed] > after[metrics.ResumeShown] {
		t.Errorf("acted %d over shown %d", after[metrics.ResumeActed], after[metrics.ResumeShown])
	}
}
