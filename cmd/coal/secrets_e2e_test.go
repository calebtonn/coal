package main

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/calebtonn/coal/internal/capture"
	"github.com/calebtonn/coal/internal/queue"
)

// secretsUnderTest are matched texts that must never reach disk, output
// or git history.
var secretsUnderTest = []string{
	"sk-ant-api03-abcdefghijklmnopqrstuvwxyz0123",
	"ghp_abcdefghijklmnopqrstuvwxyz0123456789",
	"AKIAABCDEFGHIJKLMNOP",
	"MIIEowIBAAKCAQEAsecretpemmaterial",
	"-----BEGIN RSA PRIVATE KEY-----",
	"hunter2hunter2",
	"sk_live_4eC39HqLyjWDarjtT1zdp7dc",
}

// hookRaw runs coal hook <name> in process with payload on stdin and
// returns stdout.
func hookRaw(t *testing.T, home, name string, payload map[string]any) string {
	t.Helper()
	b, err := json.Marshal(payload)
	must(t, err)
	var out bytes.Buffer
	root := rootCmd()
	root.SetIn(bytes.NewReader(b))
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{"--home", home, "hook", name})
	if err := root.Execute(); err != nil {
		t.Fatalf("hook %s: %v", name, err)
	}
	return out.String()
}

// noSecrets fails when any secret is in text.
func noSecrets(t *testing.T, where, text string) {
	t.Helper()
	for _, s := range secretsUnderTest {
		if strings.Contains(text, s) {
			t.Errorf("%s holds %q", where, s)
		}
	}
}

func TestSecretsNeverReachTheStore(t *testing.T) {
	base, _ := filepath.EvalSymlinks(t.TempDir())
	t.Setenv("HOME", filepath.Join(base, "home"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(base, "claude"))
	home, project := filepath.Join(base, "coal"), filepath.Join(base, "budget")
	must(t, os.MkdirAll(filepath.Join(project, ".git"), 0o755))
	must(t, os.WriteFile(filepath.Join(project, "budget.html"), []byte("<h1>Budget</h1>"), 0o644))

	sid := "5e2f9a10-7c3b-4d11-8a6e-0b1c2d3e4f50"
	transcript := filepath.Join(base, "claude", "projects", "-budget", sid+".jsonl")
	must(t, os.MkdirAll(filepath.Dir(transcript), 0o755))
	// The transcript is where the extraction at SessionEnd reads from. The
	// first paragraph puts a key where a 300-character cut would split it.
	para := strings.Repeat("Built the page with charts and a CSV export. ", 6) + "Key ghp_abcdefghijklmnopqrstuvwxyz0123456789 used. "
	lines := []map[string]any{
		{"type": "user", "sessionId": sid, "cwd": project, "timestamp": "2026-12-01T09:00:00.000Z",
			"message": map[string]any{"role": "user", "content": "Build a household budget tracker with key sk-ant-api03-abcdefghijklmnopqrstuvwxyz0123 in HTML"}},
		{"type": "assistant", "sessionId": sid, "cwd": project, "timestamp": "2026-12-01T09:05:00.000Z",
			"message": map[string]any{"id": "m1", "role": "assistant", "content": []map[string]any{
				{"type": "text", "text": para + "\n\nNext step: rotate AKIAABCDEFGHIJKLMNOP and password = \"hunter2hunter2\""}}}},
	}
	var tb bytes.Buffer
	for _, l := range lines {
		b, _ := json.Marshal(l)
		tb.Write(append(b, '\n'))
	}
	must(t, os.WriteFile(transcript, tb.Bytes(), 0o644))

	prompt := "Build a household budget tracker with my key sk-ant-api03-abcdefghijklmnopqrstuvwxyz0123 in HTML.\n" +
		"Also ghp_abcdefghijklmnopqrstuvwxyz0123456789 and AKIAABCDEFGHIJKLMNOP and sk_live_4eC39HqLyjWDarjtT1zdp7dc.\n" +
		"-----BEGIN RSA PRIVATE KEY-----\nMIIEowIBAAKCAQEAsecretpemmaterial\n-----END RSA PRIVATE KEY-----\n"
	common := map[string]any{"session_id": sid, "transcript_path": transcript, "cwd": project}
	with := func(kv map[string]any) map[string]any {
		out := map[string]any{}
		for k, v := range common {
			out[k] = v
		}
		for k, v := range kv {
			out[k] = v
		}
		return out
	}

	hookRaw(t, home, "session-start", with(map[string]any{"hook_event_name": "SessionStart", "source": "startup", "model": "m"}))
	hookRaw(t, home, "user-prompt-submit", with(map[string]any{"hook_event_name": "UserPromptSubmit", "prompt": prompt}))
	hookRaw(t, home, "post-tool-use", with(map[string]any{"hook_event_name": "PostToolUse", "tool_name": "Write",
		"tool_input": map[string]any{"file_path": filepath.Join(project, "budget.html")}}))
	hookRaw(t, home, "stop", with(map[string]any{"hook_event_name": "Stop", "last_assistant_message": para + "\n\nNext step: rotate AKIAABCDEFGHIJKLMNOP"}))
	hookRaw(t, home, "session-end", with(map[string]any{"hook_event_name": "SessionEnd", "reason": "other"}))

	// A producer that bypasses capture still cannot put a secret in queue/.
	must(t, queue.Enqueue(home, &capture.Event{Tool: "other", SessionRef: "x:1", Kind: capture.KindPrompt, Prompt: prompt, LastAssistantMessage: prompt}))
	queued, _ := filepath.Glob(filepath.Join(home, "queue", "*.json"))
	if len(queued) == 0 {
		t.Fatal("no queued event to inspect")
	}
	for _, q := range queued {
		b, _ := os.ReadFile(q)
		noSecrets(t, q, string(b))
	}

	// Fold everything (the session end waits in the queue until now), then
	// commit the pending history through a command that is not a hook.
	coal(t, home, "queue", "drain")
	findOut := coal(t, home, "find", "budget")
	noSecrets(t, "coal find", findOut)
	if !strings.Contains(findOut, "[redacted: sk- key]") {
		t.Errorf("coal find shows no marker:\n%s", findOut)
	}

	// Every file in the data directory outside .git: manifests, queue,
	// queue/failed, sessions, logs, the index.
	var total int
	must(t, filepath.WalkDir(home, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			if d.IsDir() && d.Name() == ".git" {
				return filepath.SkipDir
			}
			return err
		}
		b, _ := os.ReadFile(p)
		noSecrets(t, p, string(b))
		total++
		return nil
	}))
	if total < 4 {
		t.Fatalf("walked %d files", total)
	}
	manifests, _ := filepath.Glob(filepath.Join(home, "manifests", "*.json"))
	if len(manifests) != 1 {
		t.Fatalf("manifests: %v", manifests)
	}
	raw, _ := os.ReadFile(manifests[0])
	var m struct {
		ID     string
		Intent struct{ Summary, Source string }
		State  struct{ Summary, NextStep string }
	}
	must(t, json.Unmarshal(raw, &m))
	t.Logf("summary %q\nstate.summary %q\nnextStep %q", m.Intent.Summary, m.State.Summary, m.State.NextStep)
	if m.Intent.Source != "user" || !strings.HasPrefix(m.Intent.Summary, "Build a household budget tracker with my key [redacted: sk- key]") {
		t.Errorf("intent: %+v", m.Intent)
	}
	if !strings.Contains(m.State.NextStep, "[redacted: AWS access key]") {
		t.Errorf("nextStep: %q", m.State.NextStep)
	}
	if len(m.Intent.Summary) > 200 {
		t.Errorf("summary is %d bytes", len(m.Intent.Summary))
	}
	if sess, _ := filepath.Glob(filepath.Join(home, "sessions", "*.json")); len(sess) == 0 {
		t.Error("no session scratch to inspect")
	}

	// The history, every commit of it, in full patches.
	if _, err := exec.LookPath("git"); err == nil {
		out, err := exec.Command("git", "-C", home, "log", "-p", "--all").CombinedOutput()
		must(t, err)
		if len(out) == 0 {
			t.Error("empty history")
		}
		noSecrets(t, "git log -p", string(out))
	}

	// Every way to read the manifest back shows the marker, not the key.
	show := coal(t, home, "show", m.ID)
	noSecrets(t, "coal show", show)
	if !strings.Contains(show, "[redacted: sk- key]") {
		t.Errorf("coal show:\n%s", show)
	}
	// The next session start prints the resume line and the model context.
	out := hookRaw(t, home, "session-start", with(map[string]any{"hook_event_name": "SessionStart", "source": "resume", "model": "m"}))
	noSecrets(t, "SessionStart output", out)
	if !strings.Contains(out, "[redacted: ") {
		t.Errorf("SessionStart output has no marker:\n%s", out)
	}
	// Reindex rebuilds the FTS index from the manifests alone, with no secret in it.
	coal(t, home, "reindex")
	if b, err := os.ReadFile(filepath.Join(home, "index.db")); err == nil {
		noSecrets(t, "index.db", string(b))
	}
}

// A manifest written before the fix is redacted on every read path, and
// reindex does not feed the secret to the index.
func TestLegacyManifestNeverShowsItsSecret(t *testing.T) {
	home := t.TempDir()
	coal(t, home, "init")
	out := coal(t, home, "add", "--intent", "Budget tracker legacy")
	id := strings.Fields(out)[len(strings.Fields(out))-1]
	p, err := filepath.Glob(filepath.Join(home, "manifests", "*.json"))
	must(t, err)
	raw, _ := os.ReadFile(p[0])
	key := secretsUnderTest[0]
	must(t, os.WriteFile(p[0], []byte(strings.Replace(string(raw), "Budget tracker legacy", "Budget tracker legacy "+key, 1)), 0o600))

	coal(t, home, "reindex")
	for _, args := range [][]string{{"find", "budget"}, {"find", "legacy"}, {"show", id}} {
		got := coal(t, home, args...)
		noSecrets(t, strings.Join(args, " "), got)
		if !strings.Contains(got, "[redacted: sk- key]") {
			t.Errorf("%v: no marker:\n%s", args, got)
		}
	}
	if b, err := os.ReadFile(filepath.Join(home, "index.db")); err == nil {
		noSecrets(t, "index.db", string(b))
	}
}

// A Slack token in --intent is stored whole-redacted: the manifest on disk
// holds no piece of it (the Security review's H1 repro).
func TestAddIntentRedactsWholeSlackToken(t *testing.T) {
	home := t.TempDir()
	out := coal(t, home, "add", "--intent", "Wire up Slack with "+"xoxp-"+"1111-2222-SECRETvalue99 for the budget bot")
	id := strings.TrimSpace(strings.Fields(out)[0])
	raw, err := os.ReadFile(filepath.Join(home, "manifests", id+".json"))
	must(t, err)
	for _, piece := range []string{"xoxp", "1111-2222", "SECRETvalue99", "SECRET", "value99", "2222-SE"} {
		if strings.Contains(string(raw), piece) {
			t.Errorf("manifest holds %q:\n%s", piece, raw)
		}
	}
	if !strings.Contains(string(raw), "[redacted: Slack token]") || !strings.Contains(string(raw), "for the budget bot") {
		t.Errorf("manifest:\n%s", raw)
	}
	idx, _ := os.ReadFile(filepath.Join(home, "index.db"))
	if strings.Contains(string(idx), "SECRETvalue99") {
		t.Error("index.db holds the token")
	}
}
