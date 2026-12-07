package main

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/spf13/cobra"

	"github.com/calebtonn/coal/internal/manifest"
	"github.com/calebtonn/coal/internal/metrics"
	"github.com/calebtonn/coal/internal/store"
)

func init() { register(purgeCmd) }

const purgedReason = "purged"

var hex64 = regexp.MustCompile(`^[0-9a-f]{64}$`)

// purgeRef is one artifact that points at the purged body.
type purgeRef struct {
	id, summary, title string
	versions           []int // 1-based version numbers with the hash
	latest             bool  // the artifact's current body is the hash
}

// purgeRefs lists every artifact and version in ms that references hash.
func purgeRefs(ms []*manifest.Manifest, hash string) []purgeRef {
	var refs []purgeRef
	for _, m := range ms {
		for _, art := range m.Artifacts {
			r := purgeRef{id: m.ID, summary: m.Intent.Summary, title: art.Title, latest: art.Hash == hash && art.Skipped == ""}
			for i, v := range art.Versions {
				// A version with skipped set has no stored body and a blind
				// hash already; purge leaves it and its note alone.
				if v.Hash == hash && v.Skipped == "" {
					r.versions = append(r.versions, i+1)
				}
			}
			if r.latest || len(r.versions) > 0 {
				refs = append(refs, r)
			}
		}
	}
	return refs
}

// markPurged sets skipped on every version with hash, and on the artifact
// when its current body is hash, and replaces hash with blind, the salted
// blind hash of the body, so the manifest keeps no plain SHA-256 of a
// secret. Versions are found by their hash; the artifact keeps its
// identity, the uri (ADR-019), and the top-level hash keeps mirroring the
// latest version. It reports whether anything changed.
func markPurged(m *manifest.Manifest, hash, blind string) bool {
	changed := false
	for i := range m.Artifacts {
		art := &m.Artifacts[i]
		for j := range art.Versions {
			if v := &art.Versions[j]; v.Hash == hash && v.Skipped == "" {
				v.Hash, v.Skipped, changed = blind, purgedReason, true
			}
		}
		if art.Hash == hash && art.Skipped == "" {
			art.Hash, art.Skipped, changed = blind, purgedReason, true
		}
	}
	return changed
}

// purgeHelp is the long help of coal purge, which also lists what purge
// leaves alone.
const purgeHelp = `Remove artifacts/<hex> and any open copy of it (open copies are found by the first 8 hex
digits of the hash in the name and removed only when their content hashes to the full
hash, so a copy edited in a viewer stays), and mark every artifact version that
used it as skipped: "purged". Each such version's hash is replaced by the salted blind
hash of the body (HMAC-SHA256 with the data directory's salt), the same value a body
skipped at registration gets, so the manifest keeps no plain SHA-256 of the secret.
Manifests are kept. Asks for "yes" unless --yes is given.

Purge refuses, and deletes nothing, when any manifest cannot be read, because that
manifest might reference the body. It names the unreadable files. --force goes on
anyway and lists the manifests it could not mark.

Purge does not remove:
  - text in manifest fields (summary, nextStep, openQuestions, and so on)
  - events in queue/failed/ (see coal queue prune)
  - files in sessions/
  - the data directory's .git history: older manifests there still hold the plain
    hash, and purge never rewrites history. To scrub it, run git filter-repo yourself;
    docs/04-INTENT-MANIFEST.md has the recipe.
  - copies of the body outside the data directory, such as one a tool saved elsewhere`

// openCopiesOf returns the coal open copies of the body with the given
// hash. A copy's name carries only the first 8 hex digits of the hash, so
// a name match is a candidate and the file's content decides: only a
// regular file whose SHA-256 is the full hash counts. A copy another body
// shares a prefix with, or one edited in a viewer, is left alone.
func openCopiesOf(home, hexHash string) []string {
	cands, _ := filepath.Glob(filepath.Join(home, "tmp", hexHash[:8]+"-*"))
	var out []string
	for _, c := range cands {
		if st, err := os.Lstat(c); err != nil || !st.Mode().IsRegular() {
			continue
		}
		data, err := os.ReadFile(c)
		if err != nil {
			continue
		}
		if sum := sha256.Sum256(data); hex.EncodeToString(sum[:]) == hexHash {
			out = append(out, c)
		}
	}
	return out
}

func purgeCmd() *cobra.Command {
	var yes, force bool
	cmd := &cobra.Command{
		Use:   "purge <hash>",
		Short: "Delete an artifact body that holds a secret (the one exception to never-delete)",
		Long:  purgeHelp,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			hexHash := strings.ToLower(strings.TrimPrefix(args[0], "sha256:"))
			if !hex64.MatchString(hexHash) {
				return fmt.Errorf("%q is not a full sha256 artifact hash (64 hex characters, optionally prefixed sha256:)", args[0])
			}
			hash := "sha256:" + hexHash
			a, _, err := openApp("")
			if err != nil {
				return err
			}
			defer a.Close()
			out := cmd.OutOrStdout()
			ms, listErrs := a.Store.List()
			// An unreadable manifest may reference the body. Marking is how
			// no manifest points at a body that is silently gone, so go on
			// only when the person says to.
			var unreadable []string
			for _, e := range listErrs {
				name := "manifests/"
				if re, ok := errors.AsType[*store.ReadError](e); ok {
					if re.File != "manifests" { // the directory itself
						name = "manifests/" + re.File
					}
				}
				unreadable = append(unreadable, name)
			}
			if len(unreadable) > 0 && !force {
				return fmt.Errorf("%d manifest files cannot be read, and one of them may reference %s; nothing was deleted:\n  %s\nFix or move them and run purge again, or use --force to purge anyway",
					len(unreadable), hash, strings.Join(unreadable, "\n  "))
			}
			refs := purgeRefs(ms, hash)
			body := a.Store.ArtifactPath(hash)
			copies := openCopiesOf(a.Store.Dir(), hexHash)
			st, statErr := os.Stat(body)
			if statErr != nil && len(refs) == 0 && len(copies) == 0 {
				// A purged hash is no longer in any manifest, so a second purge
				// ends up here.
				fmt.Fprintf(out, "nothing to purge: no body and no manifest references %s\n", hash)
				return nil
			}

			fmt.Fprintf(out, "This permanently deletes the body of %s.\n", hash)
			if statErr == nil {
				fmt.Fprintf(out, "  body: %s (%d bytes)\n", body, st.Size())
			} else {
				fmt.Fprintf(out, "  body: %s (already gone)\n", body)
			}
			for _, c := range copies {
				fmt.Fprintf(out, "  open copy: %s\n", c)
			}
			for _, r := range refs {
				where := fmt.Sprintf("versions %v", r.versions)
				if r.latest {
					where += ", current body"
				}
				fmt.Fprintf(out, "  manifest %s %q, artifact %q: %s\n", r.id, truncate(oneLine(r.summary), 40), r.title, where)
			}
			fmt.Fprintf(out, "Each of those versions will be marked skipped: %q and get a salted blind hash in place of the SHA-256. No manifest is deleted.\n", purgedReason)
			if !yes {
				fmt.Fprint(out, "Type yes to continue: ")
				line, _ := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
				if strings.TrimSpace(line) != "yes" {
					return errors.New("not purged")
				}
			}

			// The blind hash covers the body bytes, so it is computed before
			// the body is deleted. Mark first, then delete: if a step fails,
			// running purge again finishes the job, and no manifest points at
			// a body silently gone.
			blind, _, err := a.Store.BlindHashOfBody(hash)
			if err != nil {
				return fmt.Errorf("hashing the body: %w; nothing was deleted", err)
			}
			marked := map[string]bool{}
			for _, r := range refs {
				if marked[r.id] {
					continue
				}
				_, err := a.Update(r.id, 0, func(m *manifest.Manifest) error {
					if !markPurged(m, hash, blind) {
						return store.ErrNoChange
					}
					return nil
				}, store.Op{Tool: "coal-cli", Action: "purge"})
				if err != nil {
					return fmt.Errorf("marking %s: %w; nothing was deleted", r.id, err)
				}
				marked[r.id] = true
			}
			for _, p := range append(copies, body) {
				if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
					return err
				}
			}
			// The log names the blind hash: the plain digest is the
			// fingerprint purge exists to remove.
			a.Store.Log("purge %s", blind)
			metrics.Record(a.Store.Dir(), metrics.Purge, map[string]any{"manifests": len(marked)})
			fmt.Fprintf(out, "purged %s from %d manifests\n", hash, len(marked))
			if len(unreadable) > 0 {
				fmt.Fprintf(out, "could not mark %d unreadable manifest files, which may still reference the hash:\n  %s\n",
					len(unreadable), strings.Join(unreadable, "\n  "))
			}
			fmt.Fprintln(out, "The data directory's .git history still holds older manifests with the plain hash; purge does not rewrite history. See docs/04-INTENT-MANIFEST.md for a scrub recipe.")
			return nil
		},
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "do not ask for confirmation")
	cmd.Flags().BoolVar(&force, "force", false, "purge even when some manifest files cannot be read")
	return cmd
}
