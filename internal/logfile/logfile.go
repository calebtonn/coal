// Package logfile appends lines to the data directory's logs/coal.log,
// which hooks, the queue and the CLI share. The file rotates at MaxBytes
// to coal.log.1 (one older file is kept), so a hook that fails on every
// call for days cannot fill the disk (#54). Writing is best effort and
// never fails the caller.
package logfile

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/calebtonn/coal/internal/manifest"
)

// MaxBytes is the size at which coal.log rotates.
const MaxBytes = 5 << 20

// Path returns logs/coal.log under the data directory home.
func Path(home string) string { return filepath.Join(home, "logs", "coal.log") }

// Printf appends one timestamped line to logs/coal.log under home. An
// empty home writes nothing.
func Printf(home, format string, args ...any) {
	if home == "" {
		return
	}
	path := Path(home)
	if os.MkdirAll(filepath.Dir(path), 0o700) != nil {
		return
	}
	line := fmt.Sprintf("%s %s\n", manifest.Now(), fmt.Sprintf(format, args...))
	// Several processes append at once. Two may both see the file over the
	// limit and both rename; the second rename then moves a fresh, short
	// file over coal.log.1. That loses at most a few lines, never blocks.
	if fi, err := os.Stat(path); err == nil && fi.Size()+int64(len(line)) > MaxBytes {
		os.Rename(path, path+".1")
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	f.WriteString(line) // one write per line, so concurrent appends do not interleave
	f.Close()
}
