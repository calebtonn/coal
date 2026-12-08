package fold

import (
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/calebtonn/coal/internal/capture"
	"github.com/calebtonn/coal/internal/manifest"
	"github.com/calebtonn/coal/internal/metrics"
	"github.com/calebtonn/coal/internal/summarize"
)

// Tests for the gate counters session_attached and resume_acted (#21).

const (
	refOne   = "7c1f3e2a-5b4d-4e8f-9a01-2b3c4d5e6f70"
	refTwo   = "8d2a4f3b-6c5e-4f90-8b12-3c4d5e6f7a81"
	refThree = "9e3b5a4c-7d6f-4aa1-9c23-4d5e6f7a8b92"
)

func (v *env) as(ref, source, prompt string) func(*capture.Event) {
	return func(e *capture.Event) {
		e.SessionRef = capture.SessionRef(ref)
		if source != "" {
			e.Source = source
		}
		if prompt != "" {
			e.Prompt = prompt
		}
	}
}

func (v *env) counts() map[string]int {
	v.t.Helper()
	sm, err := metrics.Summarize(v.a.Store.Dir(), time.Time{})
	if err != nil {
		v.t.Fatal(err)
	}
	return sm.Counts
}

// firstSession creates the manifest by writing a file, as session one.
func (v *env) firstSession() string {
	v.t.Helper()
	v.send("session-start.json", "SessionStart", nil)
	v.send("user-prompt-submit.json", "UserPromptSubmit", nil)
	v.write("budget.html", "<h1>x</h1>")
	v.send("post-tool-use-write.json", "PostToolUse", nil)
	v.send("stop.json", "Stop", nil)
	v.send("session-end.json", "SessionEnd", nil)
	return v.all()[0].ID
}

// startChat starts a chat-only session in the project.
func (v *env) startChat(ref, source string) {
	v.t.Helper()
	v.send("session-start-resume.json", "SessionStart", v.as(ref, source, ""))
}

func (v *env) want(attached, acted int) {
	v.t.Helper()
	c := v.counts()
	if c[metrics.SessionAttached] != attached || c[metrics.ResumeActed] != acted || c[metrics.ManifestCreated] != 1 {
		v.t.Errorf("counts: attached %d (want %d), acted %d (want %d), created %d", c[metrics.SessionAttached], attached, c[metrics.ResumeActed], acted, c[metrics.ManifestCreated])
	}
}

// The issue's scenario: chat-only sessions attach, and only the one whose
// first prompt continues the work acts on the resume line.
func TestGateChatOnlySessions(t *testing.T) {
	v := setup(t)
	v.firstSession()
	v.want(0, 0)

	v.startChat(refTwo, "startup")
	v.send("user-prompt-submit.json", "UserPromptSubmit", v.as(refTwo, "", "What does the footer do in this page?"))
	v.send("stop.json", "Stop", v.as(refTwo, "", ""))
	v.send("session-end.json", "SessionEnd", v.as(refTwo, "", ""))

	v.startChat(refThree, "startup")
	v.send("user-prompt-submit.json", "UserPromptSubmit", v.as(refThree, "", "continue"))
	v.send("stop.json", "Stop", v.as(refThree, "", ""))
	v.send("session-end.json", "SessionEnd", v.as(refThree, "", ""))
	v.want(2, 1)
}

func TestGateRepeatedStartsCountOnce(t *testing.T) {
	v := setup(t)
	v.firstSession()
	v.startChat(refTwo, "startup")
	v.startChat(refTwo, "compact")
	v.startChat(refTwo, "clear")
	v.send("user-prompt-submit.json", "UserPromptSubmit", v.as(refTwo, "", "continue"))
	v.send("user-prompt-submit.json", "UserPromptSubmit", v.as(refTwo, "", "yes please"))
	v.send("stop.json", "Stop", v.as(refTwo, "", ""))
	v.want(1, 1)
}

// A session whose SessionStart was not folded still attaches, once, when
// its first write finds the manifest.
func TestGateAttachAtWrite(t *testing.T) {
	v := setup(t)
	v.firstSession()
	v.write("more.html", "<p>m</p>")
	v.send("post-tool-use-write.json", "PostToolUse", func(e *capture.Event) {
		v.as(refTwo, "", "")(e)
		e.Path = v.project + "/more.html"
	})
	v.send("post-tool-use-write.json", "PostToolUse", func(e *capture.Event) {
		v.as(refTwo, "", "")(e)
		e.Path = v.project + "/budget.html"
	})
	// Never shown a resume line, so nothing was acted on.
	v.want(1, 0)
}

func TestGateNewTopicAndSlashCommand(t *testing.T) {
	v := setup(t)
	v.firstSession()
	v.startChat(refTwo, "startup")
	v.send("user-prompt-submit.json", "UserPromptSubmit", v.as(refTwo, "", "Build me a todo app"))
	v.send("stop.json", "Stop", v.as(refTwo, "", ""))
	v.send("session-end.json", "SessionEnd", v.as(refTwo, "", ""))
	v.want(1, 0)

	// A slash command and injected text do not use up the first-prompt
	// slot; the reply after them is the first real prompt.
	v.startChat(refThree, "startup")
	v.send("user-prompt-submit.json", "UserPromptSubmit", v.as(refThree, "", "/compact"))
	v.send("user-prompt-submit.json", "UserPromptSubmit", v.as(refThree, "", "<system-reminder>x</system-reminder>"))
	v.want(2, 0)
	v.send("user-prompt-submit.json", "UserPromptSubmit", v.as(refThree, "", "ok go ahead"))
	v.want(2, 1)
}

// What coal_update_state does, seen only through the stamp: a resumed
// chat-only session counts when it is folded at Stop or SessionEnd.
func TestGateStateStamp(t *testing.T) {
	for _, end := range []string{"Stop", "SessionEnd"} {
		t.Run(end, func(t *testing.T) {
			v := setup(t)
			id := v.firstSession()
			v.startChat(refTwo, "startup")
			// Make the stamp at least as late as the session start.
			v.a.Update(id, 0, func(m *manifest.Manifest) error {
				m.State.NextStep = "Add charts"
				manifest.StampState(m, "coal-mcp")
				return nil
			}, op("test"))
			if end == "Stop" {
				v.send("stop.json", "Stop", v.as(refTwo, "", ""))
				v.send("stop.json", "Stop", v.as(refTwo, "", ""))
			} else {
				v.send("session-end.json", "SessionEnd", v.as(refTwo, "", ""))
			}
			v.want(1, 1)
		})
	}
}

func TestGateSummarizerStampDoesNotCount(t *testing.T) {
	v := setup(t)
	id := v.firstSession()
	v.startChat(refTwo, "startup")
	v.a.Update(id, 0, func(m *manifest.Manifest) error {
		manifest.StampState(m, summarize.Tool)
		return nil
	}, op("test"))
	v.send("stop.json", "Stop", v.as(refTwo, "", ""))
	v.send("session-end.json", "SessionEnd", v.as(refTwo, "", ""))
	v.want(1, 0)
}

// A session that never ends is closed out by the next SessionStart once
// it is stale; a stamp recorded during it still counts.
func TestGateStateStampStaleCloseOut(t *testing.T) {
	v := setup(t)
	id := v.firstSession()
	v.startChat(refTwo, "startup")
	v.a.Update(id, 0, func(m *manifest.Manifest) error {
		manifest.StampState(m, "coal-mcp")
		return nil
	}, op("test"))
	// Age the scratch file and the start, as a session killed yesterday.
	var s Session
	if err := v.a.Store.ReadSession(capture.SessionRef(refTwo), &s); err != nil {
		t.Fatal(err)
	}
	s.StartedAt = time.Now().Add(-48 * time.Hour).UTC().Format(time.RFC3339)
	if err := v.a.Store.WriteSession(s.SessionRef, &s); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-48 * time.Hour)
	os.Chtimes(v.a.Store.SessionPath(s.SessionRef), old, old)
	// The next session starting closes the stale one out.
	v.startChat(refThree, "startup")
	v.want(2, 1)
}

// A stamp whose time does not parse never counts as recorded this session.
func TestGateUnreadableStampDoesNotCount(t *testing.T) {
	for _, end := range []string{"Stop", "SessionEnd"} {
		t.Run(end, func(t *testing.T) {
			v := setup(t)
			id := v.firstSession()
			v.startChat(refTwo, "startup")
			v.a.Update(id, 0, func(m *manifest.Manifest) error {
				raw, err := json.Marshal(manifest.StateStamp{At: "zzzz-not-a-date", RecordedBy: "coal-mcp"})
				if err != nil {
					return err
				}
				if m.Ext == nil {
					m.Ext = map[string]json.RawMessage{}
				}
				m.Ext[manifest.StateExtKey] = raw
				return nil
			}, op("test"))
			if end == "Stop" {
				v.send("stop.json", "Stop", v.as(refTwo, "", ""))
			} else {
				v.send("session-end.json", "SessionEnd", v.as(refTwo, "", ""))
			}
			v.want(1, 0)
		})
	}
}

// A first prompt with no words is not a continuation.
func TestGateEmptyFirstPromptIsNotContinuation(t *testing.T) {
	v := setup(t)
	v.firstSession()
	v.startChat(refTwo, "startup")
	v.send("user-prompt-submit.json", "UserPromptSubmit", v.as(refTwo, "", "???"))
	v.send("stop.json", "Stop", v.as(refTwo, "", ""))
	v.send("session-end.json", "SessionEnd", v.as(refTwo, "", ""))
	v.want(1, 0)
}
