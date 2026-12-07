package store

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
)

// BlindHashOfBody returns the blind hash for the stored body named by
// hash ("sha256:<hex>"): the value RegisterArtifact would have recorded
// had it skipped that body, an HMAC-SHA256 over the body bytes with the
// data directory's salt. coal purge calls it before it deletes the body,
// so a purged version carries no checkable fingerprint of the secret.
//
// When the body file is already gone, there are no bytes to cover, so
// fromBody is false and the HMAC covers the digest string instead. That
// value is unique within the data directory and carries no plain
// SHA-256, but it differs from the one a registration-time skip would
// have recorded. It only happens when an earlier purge was interrupted or
// ran with --force and left a manifest unmarked.
func (s *Store) BlindHashOfBody(hash string) (blind string, fromBody bool, err error) {
	p := s.ArtifactPath(hash)
	if p == "" {
		return "", false, fmt.Errorf("%q is not a sha256 artifact hash", hash)
	}
	f, err := os.Open(p)
	if errors.Is(err, fs.ErrNotExist) {
		blind, err = s.blindHash(strings.NewReader("sha256:" + strings.TrimPrefix(hash, "sha256:")))
		return blind, false, err
	} else if err != nil {
		return "", false, err
	}
	defer f.Close()
	blind, err = s.blindHash(f)
	return blind, true, err
}
