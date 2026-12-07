package main

import (
	"os"
	"path/filepath"
	"regexp"
	"time"
)

// openCopyAge is how old a copy made by coal open gets before it is
// removed. Viewers get a copy, never the stored body, so a copy is
// scratch that COAL made, not user data.
const openCopyAge = 24 * time.Hour

// openCopyName matches the names viewCopy gives its files: the first
// eight hex digits of the body hash, a dash and a title, or the
// ".open-" temp file viewCopy writes before it renames. Anything else in
// tmp/, such as the summarizer's work directories, is not ours.
var openCopyName = regexp.MustCompile(`^(?:[0-9a-f]{8}-.+|\.open-.+)$`)

// cleanOpenCopies removes regular files in <home>/tmp that match
// coal open's naming and were last modified before now minus age. It
// never follows a symlink: tmp/ itself must be a real directory, and a
// link, a directory or any other non-regular entry is left alone. It
// returns how many files it removed; errors are ignored, because this is
// housekeeping.
func cleanOpenCopies(home string, age time.Duration, now time.Time) int {
	dir := filepath.Join(home, "tmp")
	if st, err := os.Lstat(dir); err != nil || !st.IsDir() {
		return 0
	}
	ents, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range ents {
		if !openCopyName.MatchString(e.Name()) || !e.Type().IsRegular() {
			continue
		}
		p := filepath.Join(dir, e.Name())
		if st, err := os.Lstat(p); err != nil || !st.Mode().IsRegular() || now.Sub(st.ModTime()) < age {
			continue
		}
		if os.Remove(p) == nil {
			n++
		}
	}
	return n
}
