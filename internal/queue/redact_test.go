package queue

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/calebtonn/coal/internal/capture"
)

func TestEnqueueRedacts(t *testing.T) {
	dir := t.TempDir()
	key := "AKIAABCDEFGHIJKLMNOP"
	e := ev(capture.KindTurnEnd)
	e.Prompt, e.LastAssistantMessage = "use "+key, "ok "+key
	if err := Enqueue(dir, e); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(Dir(dir), e.ID+".json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), key) || strings.Count(string(b), "[redacted: AWS access key]") != 2 {
		t.Errorf("queued event: %s", b)
	}
	// An event with no secret is stored as it was.
	plain := ev(capture.KindPrompt)
	plain.Prompt = "Build a budget tracker"
	if err := Enqueue(dir, plain); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(Dir(dir), plain.ID+".json")); !strings.Contains(string(b), `"prompt":"Build a budget tracker"`) {
		t.Errorf("plain event: %s", b)
	}
}

func TestPruneFailedMovesOldFiles(t *testing.T) {
	dir := t.TempDir()
	failed := filepath.Join(Dir(dir), "failed")
	if err := os.MkdirAll(failed, 0o700); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	write := func(name string, age time.Duration) {
		p := filepath.Join(failed, name)
		if err := os.WriteFile(p, []byte(`{"id":"`+name+`"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, now.Add(-age), now.Add(-age)); err != nil {
			t.Fatal(err)
		}
	}
	day := 24 * time.Hour
	write("old1.json", 40*day)
	write("old2.json", 31*day)
	write("fresh.json", 5*day)
	if err := os.Symlink("/etc/hostname", filepath.Join(failed, "link.json")); err != nil {
		t.Fatal(err)
	}
	n, err := PruneFailed(dir, 30*day, now)
	if err != nil || n != 2 {
		t.Fatalf("moved %d, %v", n, err)
	}
	left, _ := os.ReadDir(failed)
	var names []string
	for _, e := range left {
		names = append(names, e.Name())
	}
	if strings.Join(names, ",") != "fresh.json,link.json" {
		t.Errorf("left in failed: %v", names)
	}
	trash, _ := filepath.Glob(filepath.Join(dir, "trash", "queue-failed.old*.json"))
	if len(trash) != 2 {
		t.Errorf("trash: %v", trash)
	}
	if b, _ := os.ReadFile(trash[0]); !strings.Contains(string(b), "old") {
		t.Errorf("moved content lost: %s", b)
	}
	if n, err := PruneFailed(dir, 30*day, now); err != nil || n != 0 {
		t.Errorf("second prune: %d, %v", n, err)
	}
	// No failed/ at all is not an error.
	if n, err := PruneFailed(t.TempDir(), day, now); err != nil || n != 0 {
		t.Errorf("empty dir: %d, %v", n, err)
	}
}
