package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/calebtonn/coal/internal/paths"
)

func TestInitHomeIdempotent(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "coal")
	if err := initHome(dir); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(dir, "config.json")
	if err := os.WriteFile(cfg, []byte("{\"version\":\"0.1\",\"kept\":true}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := initHome(dir); err != nil {
		t.Fatal(err)
	}
	for _, sub := range paths.Subdirs {
		if fi, err := os.Stat(filepath.Join(dir, sub)); err != nil || !fi.IsDir() {
			t.Fatalf("missing %s: %v", sub, err)
		}
	}
	b, _ := os.ReadFile(cfg)
	if string(b) != "{\"version\":\"0.1\",\"kept\":true}\n" {
		t.Fatalf("config.json was overwritten: %s", b)
	}
}

func TestInitNextSteps(t *testing.T) {
	bin := "/opt/my tools/coal"
	got := initNextSteps(bin, "/data/coal", false)
	for _, want := range []string{
		"'/opt/my tools/coal' adapter install claude-code --settings ~/.claude/settings.json",
		"'/opt/my tools/coal' new --intent",
		"'/opt/my tools/coal' find",
		"~/Library/Application Support/Claude/claude_desktop_config.json",
		"~/.cursor/mcp.json",
		".cursor/mcp.json in a project",
		"claude mcp add coal -- '/opt/my tools/coal' mcp",
		"Restart the client",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "COAL_HOME") {
		t.Errorf("default home must not mention COAL_HOME:\n%s", got)
	}
	// The JSON block must parse and name the binary, "mcp" and no env.
	start := strings.Index(got, "{")
	end := strings.LastIndex(got[:strings.Index(got, "3. Record")], "}")
	var cfg struct {
		MCPServers map[string]struct {
			Command string            `json:"command"`
			Args    []string          `json:"args"`
			Env     map[string]string `json:"env"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal([]byte(got[start:end+1]), &cfg); err != nil {
		t.Fatalf("MCP block is not JSON: %v\n%s", err, got)
	}
	c := cfg.MCPServers["coal"]
	if c.Command != bin || len(c.Args) != 1 || c.Args[0] != "mcp" || c.Env != nil {
		t.Errorf("unexpected server entry: %+v", c)
	}

	got = initNextSteps("/usr/local/bin/coal", "/data/coal", true)
	if !strings.Contains(got, "COAL_HOME=/data/coal /usr/local/bin/coal adapter install") ||
		!strings.Contains(got, `"COAL_HOME": "/data/coal"`) ||
		!strings.Contains(got, "claude mcp add -e COAL_HOME=/data/coal coal -- /usr/local/bin/coal mcp") {
		t.Errorf("custom home not carried into the hints:\n%s", got)
	}
}

// The command prints the data directory first, so scripts that read the
// first line keep working, then the next steps.
func TestInitPrintsNextSteps(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "coal")
	var out bytes.Buffer
	root := rootCmd()
	root.SetOut(&out)
	root.SetArgs([]string{"--home", dir, "init"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(out.String(), "\n")
	if lines[0] != dir {
		t.Errorf("first line = %q, want %q", lines[0], dir)
	}
	if !strings.Contains(out.String(), "adapter install claude-code --settings") || !strings.Contains(out.String(), `"mcpServers"`) {
		t.Errorf("next steps missing:\n%s", out.String())
	}
}
