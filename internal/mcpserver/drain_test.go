package mcpserver

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/calebtonn/coal/internal/capture"
	"github.com/calebtonn/coal/internal/queue"
)

// projectDir is the folder the fixture's manifest is attached to.
func projectDir(t *testing.T, f *fixture) string {
	t.Helper()
	m, err := f.app.Get(f.id)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range m.Contexts {
		if c.Kind == "path" {
			return c.Key
		}
	}
	t.Fatal("no path context")
	return ""
}

// enqueueSession queues what Claude Code's hooks leave behind for a session
// that wrote a file and ended. Nothing is folded until something drains.
func enqueueSession(t *testing.T, f *fixture, ref string) {
	t.Helper()
	proj := projectDir(t, f)
	html := filepath.Join(proj, "budget.html")
	if err := os.WriteFile(html, []byte(page1+"<p>edited</p>"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, e := range []*capture.Event{
		{Tool: "claude-code", SessionRef: ref, Cwd: proj, Kind: capture.KindSessionStart, Source: "startup"},
		{Tool: "claude-code", SessionRef: ref, Cwd: proj, Kind: capture.KindFileWritten, Path: html},
		{Tool: "claude-code", SessionRef: ref, Cwd: proj, Kind: capture.KindTurnEnd,
			LastAssistantMessage: "I added a monthly chart to budget.html.\n\nNext step: add CSV export"},
		{Tool: "claude-code", SessionRef: ref, Cwd: proj, Kind: capture.KindSessionEnd, Reason: "prompt_input_exit"},
	} {
		if err := queue.Enqueue(f.app.Store.Dir(), e); err != nil {
			t.Fatal(err)
		}
	}
}

func TestQueueFoldedBeforeRead(t *testing.T) {
	const next = "add CSV export"
	const sum = "I added a monthly chart"

	t.Run("coal_find", func(t *testing.T) {
		f := setup(t)
		enqueueSession(t, f, "claude-code:session:find")
		var out FindOutput
		f.call("coal_find", map[string]any{"query": "budget"}, &out)
		if len(out.Results) != 1 || out.Results[0].NextStep != next {
			t.Errorf("find: %+v", out.Results)
		}
	})
	t.Run("coal_get", func(t *testing.T) {
		f := setup(t)
		enqueueSession(t, f, "claude-code:session:get")
		res := f.call("coal_get", map[string]any{"id": f.id}, nil)
		b, _ := json.Marshal(res.StructuredContent)
		if !strings.Contains(string(b), next) || !strings.Contains(string(b), sum) {
			t.Errorf("get: %s", b)
		}
	})
	t.Run("active resource", func(t *testing.T) {
		f := setup(t)
		enqueueSession(t, f, "claude-code:session:active")
		res, err := f.cs.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: ActiveURI})
		if err != nil {
			t.Fatal(err)
		}
		if got := res.Contents[0].Text; !strings.Contains(got, next) {
			t.Errorf("active: %s", got)
		}
	})
	t.Run("start", func(t *testing.T) {
		f := setup(t)
		enqueueSession(t, f, "claude-code:session:start")
		_, closeLog, err := New(f.app)
		if err != nil {
			t.Fatal(err)
		}
		defer closeLog()
		m, err := f.app.Get(f.id)
		if err != nil {
			t.Fatal(err)
		}
		if m.State.NextStep != next || !strings.HasPrefix(m.State.Summary, sum) {
			t.Errorf("state: %+v", m.State)
		}
	})
}

// A queue that cannot be drained never fails the request.
func TestReadSurvivesBadQueue(t *testing.T) {
	f := setup(t)
	dir := filepath.Join(f.app.Store.Dir(), "queue")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "junk.json"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	var out FindOutput
	f.call("coal_find", map[string]any{"query": "budget"}, &out)
	if len(out.Results) != 1 {
		t.Errorf("find: %+v", out.Results)
	}
}
