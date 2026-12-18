package logfile

import (
	"os"
	"strings"
	"testing"
)

func TestPrintfRotates(t *testing.T) {
	home := t.TempDir()
	Printf(home, "first")
	if err := os.WriteFile(Path(home), []byte(strings.Repeat("x", MaxBytes-10)), 0o600); err != nil {
		t.Fatal(err)
	}
	Printf(home, "after rotation")
	cur, _ := os.ReadFile(Path(home))
	if !strings.HasSuffix(string(cur), " after rotation\n") || len(cur) > 100 {
		t.Errorf("coal.log: %.100q", cur)
	}
	if fi, err := os.Stat(Path(home) + ".1"); err != nil || fi.Size() != MaxBytes-10 {
		t.Errorf("coal.log.1: %v %v", fi, err)
	}
	if fi, _ := os.Stat(Path(home)); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode())
	}
	Printf("", "no home writes nothing")
}
