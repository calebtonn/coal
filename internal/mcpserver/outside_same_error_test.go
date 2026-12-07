package mcpserver

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// One link inside a marked project, probe, is pointed in turn at an
// outside file that exists, one that does not, a sensitive file that
// exists and a sensitive one that does not. Over MCP all four calls must
// fail with the byte-identical error text (#58, security review).
func TestRegisterOutsidePathSameError(t *testing.T) {
	f := setup(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	base := t.TempDir()
	docs := filepath.Join(base, "Documents")
	if err := os.MkdirAll(docs, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(docs, "x.txt"), []byte("plain"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, ".ssh"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".ssh", "config"), []byte("Host private"), 0o600); err != nil {
		t.Fatal(err)
	}
	probe := filepath.Join(f.proj(), "probe")
	before := artifactBodies(t, f)
	variants := []struct {
		name, target string
	}{
		{"outside, exists", filepath.Join(docs, "x.txt")},
		{"outside, missing", filepath.Join(docs, "nope.txt")},
		{"sensitive, exists", filepath.Join(home, ".ssh", "config")},
		{"sensitive, missing", filepath.Join(home, ".ssh", "nope")},
	}
	var first string
	for i, v := range variants {
		if err := os.Remove(probe); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		if err := os.Symlink(v.target, probe); err != nil {
			t.Fatal(err)
		}
		res, err := f.cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "coal_register_artifact",
			Arguments: map[string]any{"manifestId": f.id, "path": probe}})
		if err != nil {
			t.Fatal(err)
		}
		if !res.IsError {
			t.Errorf("%s: registered", v.name)
			continue
		}
		msg := resText(res)
		if i == 0 {
			first = msg
		} else if msg != first {
			t.Errorf("%s: error differs:\n got %q\nwant %q", v.name, msg, first)
		}
	}
	want := "path " + probe + " is not inside a folder where COAL is in use; send the content inline, or ask the user to run coal add --artifact from a terminal"
	if first != want && !strings.Contains(first, want) {
		t.Errorf("error text %q, want %q", first, want)
	}
	if n := artifactBodies(t, f); n != before {
		t.Errorf("%d bodies stored, had %d", n, before)
	}
}
