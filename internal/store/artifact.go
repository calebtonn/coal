package store

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/calebtonn/coal/internal/manifest"
	"github.com/calebtonn/coal/internal/marker"
)

// ArtifactInput describes one body to register. Set Path or Content.
type ArtifactInput struct {
	Path                   string
	Content                []byte
	URI, Title, Type, MIME string
	Producer               manifest.Provenance
	// Unconfined lets Path name a file anywhere that is not a sensitive
	// location. The zero value is confined (#58): Path must lie inside a
	// folder where COAL already has a verified .coal marker, see
	// verifiedRoots. Only callers that run as the user with their own
	// containment set it: coal add, the hook capture, the importer.
	Unconfined bool
}

// ErrBadPath marks a path registration that fails because of the path
// itself: outside the folders where COAL is in use, missing, or not a
// regular file. The daemon answers it with 400.
var ErrBadPath = errors.New("bad path")

// badPath wraps ErrBadPath without adding words to the message, which a
// person or model reads as is.
type badPath string

func (e badPath) Error() string        { return string(e) }
func (e badPath) Is(target error) bool { return target == ErrBadPath }

// errConfined is what a person or model sees when a path is refused.
func errConfined(p string) error {
	return badPath("path " + p + " is not inside a folder where COAL is in use; send the content inline, or ask the user to run coal add --artifact from a terminal")
}

// fileTypes lists the extensions COAL classifies, each with its artifact
// type and MIME. init registers every MIME with the mime package, so the
// host's mime.types never decides them (#22): left to the host, .md is
// text/plain on macOS and .ts is an MPEG transport stream. Every text
// format gets a text/ type, so readers treat it as text; JSON and XML
// keep the application/ types readers already know. The mime package
// adds charset=utf-8 to each text/ type.
var fileTypes = []struct{ typ, mime, exts string }{
	{"html", "text/html", "html htm"},
	{"doc", "text/markdown", "md markdown"},
	{"doc", "text/plain", "txt"},
	{"doc", "text/x-rst", "rst"},
	{"data", "application/json", "json"},
	{"data", "text/csv", "csv"},
	{"data", "text/yaml", "yaml yml"},
	{"data", "application/xml", "xml"},
	{"data", "text/tab-separated-values", "tsv"},
	{"image", "image/png", "png"},
	{"image", "image/jpeg", "jpg jpeg"},
	{"image", "image/gif", "gif"},
	{"image", "image/svg+xml", "svg"},
	{"image", "image/webp", "webp"},
	{"code", "text/x-go", "go"},
	{"code", "text/javascript", "js mjs cjs"},
	{"code", "text/typescript", "ts tsx"},
	{"code", "text/jsx", "jsx"},
	{"code", "text/x-python", "py"},
	{"code", "text/x-ruby", "rb"},
	{"code", "text/x-rust", "rs"},
	{"code", "text/x-java", "java"},
	{"code", "text/x-kotlin", "kt"},
	{"code", "text/x-c", "c h"},
	{"code", "text/x-c++", "cc cpp hpp"},
	{"code", "text/x-csharp", "cs"},
	{"code", "text/x-swift", "swift"},
	{"code", "text/x-shellscript", "sh bash zsh"},
	{"code", "text/css", "css"},
	{"code", "text/x-scss", "scss"},
	{"code", "text/x-sql", "sql"},
	{"code", "text/x-php", "php"},
	{"code", "text/x-lua", "lua"},
	{"code", "text/x-svelte", "svelte"},
	{"code", "text/x-vue", "vue"},
	{"code", "text/x-toml", "toml"},
}

var typeByExt = map[string]string{}

func init() {
	for _, f := range fileTypes {
		for e := range strings.FieldsSeq(f.exts) {
			typeByExt["."+e] = f.typ
			if err := mime.AddExtensionType("."+e, f.mime); err != nil {
				panic(err)
			}
		}
	}
}

// RegisterArtifact records a body on a manifest. Identity is (manifest,
// uri), where a new body appends a version, or the hash when there is no
// uri. Possible secrets are recorded with skipped set and never copied.
func (s *Store) RegisterArtifact(manifestID string, in ArtifactInput, op Op) (*manifest.Artifact, error) {
	// Check the manifest first, so a bad id never leaves an orphan body.
	if err := checkID(manifestID); err != nil {
		return nil, err
	}
	if _, err := os.Stat(s.manifestPath(manifestID)); errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%w: %s", ErrNotFound, manifestID)
	} else if err != nil {
		return nil, err
	}
	// Work out the body, or why it is not copied. skipSource is what the
	// blind hash covers when there is no body to read.
	body, skipped, realName := in.Content, "", ""
	var skipSource io.Reader
	if len(body) > MaxBody {
		skipped = "too large"
	}
	if in.Path != "" {
		pb, err := s.readPath(manifestID, in)
		if err != nil {
			return nil, err
		}
		if pb.closer != nil {
			defer pb.closer.Close()
		}
		body, skipped, skipSource, realName = pb.body, pb.skipped, pb.skipSource, pb.realName
		if in.URI == "" {
			in.URI = (&url.URL{Scheme: "file", Path: pb.abs}).String()
		}
		if in.Title == "" {
			in.Title = filepath.Base(pb.abs)
		}
	}
	in.URI = CanonicalURI(in.URI)
	if u, err := url.Parse(in.URI); err == nil && in.Title == "" && strings.Trim(u.Path, "/") != "" {
		in.Title = path.Base(u.Path)
	}
	in.Title = or(in.Title, "untitled")
	ext := strings.ToLower(filepath.Ext(or(in.Path, in.Title)))
	in.Type = or(in.Type, or(typeByExt[ext], "other"))
	if in.MIME == "" {
		in.MIME = guessMIME(ext, body)
	}
	if _, _, err := mime.ParseMediaType(in.MIME); err != nil {
		return nil, fmt.Errorf("artifact mime %q is not a media type: %w", in.MIME, err)
	}
	in.Producer.Tool = or(in.Producer.Tool, or(op.Tool, "coal"))
	op.Action = or(op.Action, "register artifact "+in.Title)

	if skipped == "" {
		skipped = secretRule(in, body, realName)
	}
	v := manifest.ArtifactVersion{CreatedAt: manifest.Now(), Producer: in.Producer, Skipped: skipped}
	if skipped == "" {
		sum := sha256.Sum256(body)
		hexHash := hex.EncodeToString(sum[:])
		if err := s.storeBody(hexHash, body); err != nil {
			return nil, err
		}
		size := int64(len(body))
		v.Hash, v.Size = "sha256:"+hexHash, &size
	} else {
		// No real hash or size for a body that was not copied.
		if skipSource == nil {
			skipSource = bytes.NewReader(body)
		}
		h, err := s.blindHash(skipSource)
		if err != nil {
			return nil, err
		}
		v.Hash = h
	}

	var out manifest.Artifact
	_, err := s.Update(manifestID, 0, func(m *manifest.Manifest) error {
		for i := range m.Artifacts {
			a := &m.Artifacts[i]
			if in.URI != "" && CanonicalURI(a.URI) == in.URI {
				if a.Hash == v.Hash {
					out = *a
					return ErrNoChange
				}
				if len(a.Versions) == 0 {
					a.Versions = []manifest.ArtifactVersion{{Hash: a.Hash, Size: a.Size, CreatedAt: a.CreatedAt, Producer: a.Producer, Skipped: a.Skipped}}
				}
				a.Versions = append(a.Versions, v)
				a.Hash, a.Size, a.CreatedAt, a.Producer, a.Skipped = v.Hash, v.Size, v.CreatedAt, v.Producer, v.Skipped
				out = *a
				return nil
			}
			if in.URI == "" && a.URI == "" && a.Hash == v.Hash {
				out = *a
				return ErrNoChange
			}
		}
		out = manifest.Artifact{
			Hash: v.Hash, Title: in.Title, Type: in.Type, MIME: in.MIME, URI: in.URI,
			Size: v.Size, CreatedAt: v.CreatedAt, Producer: v.Producer,
			Versions: []manifest.ArtifactVersion{v}, Skipped: skipped,
		}
		m.Artifacts = append(m.Artifacts, out)
		return nil
	}, op)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// pathBody is what readPath found for a path registration.
type pathBody struct {
	body       []byte
	skipped    string
	skipSource io.Reader // what the blind hash covers when there is no body
	abs        string
	realName   string
	closer     io.Closer
}

// afterPathCheck, when set, runs after the checks on a path and before the
// file is opened. Tests use it to swap the file in that window (#64).
var afterPathCheck func()

const changedWhileReading = "sensitive location: changed while reading"

// readPath resolves in.Path and reads it, or says why it is not read.
// When confined, the folder check runs before the sensitive-location
// check, on the path as written and again after symlinks are resolved,
// so a link inside a marked folder that points out gets the same
// refusal whether or not the target exists, and does not reveal a
// sensitive location outside the folder. The file is then opened once,
// without following a final symlink, and everything after that works
// on the open descriptor, so a swap after the checks cannot change
// what is read (#64).
func (s *Store) readPath(manifestID string, in ArtifactInput) (pathBody, error) {
	var pb pathBody
	abs, err := filepath.Abs(in.Path)
	if err != nil {
		return pb, err
	}
	pb.abs, pb.realName = abs, filepath.Base(abs)
	refuse := func(note, name string) (pathBody, error) {
		pb.skipped, pb.skipSource = note, strings.NewReader("path:"+name) // never read the file
		return pb, nil
	}
	// The confinement check runs first, on the spelled path and on a
	// loosely resolved form, so a path outside the marked folders learns
	// nothing about what exists there, including whether it is sensitive.
	var roots verifiedRoots
	if !in.Unconfined {
		roots = s.verifiedRoots(manifestID)
		if !roots.hasSpelled(abs) {
			r, complete := resolveLoose(abs)
			if !complete || !roots.hasReal(r) {
				return pb, errConfined(in.Path)
			}
		}
	}
	if note := s.sensitiveLocation(abs); note != "" {
		return refuse(note, abs)
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		if !in.Unconfined {
			r, complete := resolveLoose(abs)
			if !complete || !roots.hasReal(r) {
				return pb, errConfined(in.Path)
			}
		}
		if errors.Is(err, fs.ErrNotExist) {
			return pb, badPath(in.Path + " does not exist")
		}
		return pb, err
	}
	pb.realName = filepath.Base(real)
	if !in.Unconfined && !roots.hasReal(real) {
		return pb, errConfined(in.Path)
	}
	if note := s.sensitiveLocation(real); note != "" {
		return refuse(note, real)
	}
	st, err := os.Stat(real)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return pb, badPath(in.Path + " does not exist")
		}
		return pb, err
	}
	if !st.Mode().IsRegular() {
		return pb, badPath(in.Path + " is not a regular file")
	}
	if afterPathCheck != nil {
		afterPathCheck()
	}
	// O_NONBLOCK keeps a file swapped for a FIFO from hanging the open.
	f, err := os.OpenFile(real, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, syscall.ELOOP) {
		return refuse(changedWhileReading, real)
	}
	if err != nil {
		return pb, err
	}
	pb.closer = f
	fst, err := f.Stat()
	if err != nil {
		return pb, err
	}
	if cur, err := os.Stat(real); err != nil || !os.SameFile(fst, cur) || !fst.Mode().IsRegular() {
		return refuse(changedWhileReading, real)
	}
	// On Linux the kernel names the file behind the descriptor, which
	// catches a parent directory swapped for a link. Other systems have no
	// such name reachable without cgo or x/sys (F_GETPATH on macOS), so
	// there the open and SameFile checks are what is left.
	if runtime.GOOS == "linux" {
		got, err := os.Readlink("/proc/self/fd/" + strconv.Itoa(int(f.Fd())))
		if err != nil || s.sensitiveLocation(got) != "" || (!in.Unconfined && !roots.hasReal(got)) {
			return refuse(changedWhileReading, real)
		}
	}
	// A file with more than one hard link may be a second name for a
	// credentials file or for COAL's own data: a link made inside a
	// project to ~/.ssh/config looks like a project file to every path
	// check above, and a descriptor cannot say where its other names are.
	// So such a file is never copied. The trade-off is that a legitimate
	// hard-linked file (some package managers and backup tools make them)
	// is recorded as skipped; the user can register a copy instead.
	if sys, ok := fst.Sys().(*syscall.Stat_t); ok && uint64(sys.Nlink) > 1 {
		return refuse("hard-linked file", real)
	}
	if fst.Size() > MaxBody {
		pb.skipped, pb.skipSource = "too large", f
		return pb, nil
	}
	body, err := io.ReadAll(io.LimitReader(f, MaxBody+1))
	if err != nil {
		return pb, err
	}
	if len(body) > MaxBody { // grew after the stat
		pb.skipped, pb.skipSource = "too large", io.MultiReader(bytes.NewReader(body), f)
		return pb, nil
	}
	pb.body = body
	return pb, nil
}

// verifiedRoots holds the folders a confined path registration may use:
// each is a directory with a verified .coal marker (marker.FindVerified),
// in its resolved form and in the spellings of the manifest's context.
type verifiedRoots struct{ real, spelled []string }

// maxLinks is the most symbolic links resolveLoose follows in total,
// across all recursion. A per-level depth limit does not bound the work:
// a bomb of links s0 -> ., s_i -> s_{i-1}/s_{i-1} doubles at every level.
const maxLinks = 40

// linkBudget counts the links followed by one resolveLoose call.
type linkBudget struct {
	n      int
	capped bool
}

// resolveLoose returns where p lands once symlinks are resolved, even
// when p or some of its parents do not exist, and whether it finished
// within maxLinks. The deepest ancestor that resolves is resolved,
// symbolic links in the part that does not exist are followed when they
// can be read, and the rest is appended, so proj/dangling/x is judged by
// where dangling points. When the link budget runs out it reports
// complete=false, and the caller must not trust the returned path. It
// only ever refuses: the resolved path is checked again after
// EvalSymlinks.
func resolveLoose(p string) (string, bool) {
	b := &linkBudget{}
	r := b.resolve(filepath.Clean(p))
	return r, !b.capped
}

func (b *linkBudget) resolve(p string) string {
	vol := filepath.VolumeName(p)
	cur := vol + string(filepath.Separator)
	rest := strings.Split(strings.TrimPrefix(p[len(vol):], string(filepath.Separator)), string(filepath.Separator))
	for i, comp := range rest {
		if comp == "" {
			continue
		}
		next := filepath.Join(cur, comp)
		fi, err := os.Lstat(next)
		if err != nil {
			return filepath.Join(append([]string{cur}, rest[i:]...)...)
		}
		if fi.Mode()&fs.ModeSymlink != 0 {
			if b.n >= maxLinks {
				b.capped = true
				return filepath.Join(append([]string{cur}, rest[i:]...)...)
			}
			b.n++
			target, err := os.Readlink(next)
			if err != nil {
				return filepath.Join(append([]string{cur}, rest[i:]...)...)
			}
			if !filepath.IsAbs(target) {
				target = filepath.Join(cur, target)
			}
			cur = b.resolve(filepath.Clean(target))
			continue
		}
		cur = next
	}
	return cur
}

func (v verifiedRoots) hasReal(p string) bool    { return inRoots(p, v.real) }
func (v verifiedRoots) hasSpelled(p string) bool { return inRoots(p, v.spelled) || inRoots(p, v.real) }

// verifiedRoots finds, for each path context of manifest id, the nearest
// verified marker at or above it. A manifest's own contexts authorize
// nothing: any MCP client can record a context with any cwd. What counts
// is a marker file the store knows (a regular file you own, with one
// hard link, naming a manifest that exists in this store and has a path
// context in that folder, and is not the root, your home, a parent of
// it, or the data dir). No marker means no roots, and every path
// registration is refused.
func (s *Store) verifiedRoots(id string) verifiedRoots {
	var v verifiedRoots
	m, err := s.Get(id)
	if err != nil {
		return v
	}
	known := func(x, dir string) bool {
		named, err := s.Get(x)
		if err != nil {
			return false
		}
		return hasPathContextIn(named, dir)
	}
	data := dirForms(func() (string, error) { return filepath.Abs(s.dir) })
	for _, c := range m.Contexts {
		if c.Kind != marker.KindPath || !filepath.IsAbs(c.Key) || marker.Unanchored(c.Key) {
			continue
		}
		d, ok := marker.FindVerified(c.Key, known)
		if !ok || marker.Unanchored(d) {
			continue
		}
		bad := false
		for _, dd := range data {
			bad = bad || underFold(d, dd) || underFold(dd, d)
		}
		if bad {
			continue
		}
		v.real = append(v.real, d)
		// The context key and its parents that resolve to d are the same
		// folder as spelled, for example /var against /private/var.
		for k := filepath.Clean(c.Key); ; k = filepath.Dir(k) {
			if r, err := filepath.EvalSymlinks(k); err == nil && r == d {
				v.spelled = append(v.spelled, k)
			}
			if k == filepath.Dir(k) {
				break
			}
		}
	}
	return v
}

// hasPathContextIn reports whether m has a path context, not Unanchored,
// whose resolved form is dir or lies inside it. That is the context
// coal new, the hooks or the importer write at the same folder as the
// marker. A marker that names a real record whose project is somewhere
// else, for example a .coal in a download folder, does not count. A
// context that cannot be resolved within the link budget does not count.
// Comparison is exact, except on macOS, whose disks are usually
// case-insensitive (see underFS).
func hasPathContextIn(m *manifest.Manifest, dir string) bool {
	for _, c := range m.Contexts {
		if c.Kind != marker.KindPath || !filepath.IsAbs(c.Key) || marker.Unanchored(c.Key) {
			continue
		}
		r, complete := resolveLoose(c.Key)
		if x, err := filepath.EvalSymlinks(c.Key); err == nil {
			r = x
			complete = true
		}
		if !complete {
			continue
		}
		if underFS(r, dir) || underFS(filepath.Clean(c.Key), dir) {
			return true
		}
	}
	return false
}

func inRoots(p string, roots []string) bool {
	return slices.ContainsFunc(roots, func(r string) bool { return under(p, r) })
}

// CanonicalURI is the form artifact URIs are stored and compared in, so
// one file reached through two spellings is one artifact: scheme and host
// lowercased, the path decoded and re-encoded one way, and a trailing
// slash dropped. Use it for every lookup by uri. A string that does not
// parse as a URL is returned trimmed.
func CanonicalURI(raw string) string {
	raw = StripURIUserinfo(strings.TrimSpace(raw))
	u, err := url.Parse(raw)
	if err != nil || raw == "" {
		return raw
	}
	u.Scheme, u.Host = strings.ToLower(u.Scheme), strings.ToLower(u.Host)
	u.RawPath = "" // re-encode from the decoded Path
	if len(u.Path) > 1 {
		u.Path = strings.TrimSuffix(u.Path, "/")
	}
	return u.String()
}

func guessMIME(ext string, body []byte) string {
	if t := mime.TypeByExtension(ext); t != "" {
		return t
	}
	sample := body[:min(len(body), 8192)]
	for i := 0; i < 3 && len(sample) < len(body) && !utf8.Valid(sample); i++ {
		sample = sample[:len(sample)-1]
	}
	if !bytes.ContainsRune(sample, 0) && utf8.Valid(sample) {
		return "text/plain; charset=utf-8"
	}
	return "application/octet-stream"
}

// storeBody writes artifacts/<hex> unless it is already there.
func (s *Store) storeBody(hexHash string, body []byte) error {
	p := filepath.Join(s.dir, "artifacts", hexHash)
	if _, err := os.Stat(p); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return writeAtomic(p, body)
}

var hexPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

// ArtifactPath returns the body path for "sha256:<hex>" or "<hex>", or "" if invalid.
func (s *Store) ArtifactPath(hash string) string {
	h := strings.TrimPrefix(hash, "sha256:")
	if !hexPattern.MatchString(h) {
		return ""
	}
	return filepath.Join(s.dir, "artifacts", h)
}

// ReadArtifact returns a stored body.
func (s *Store) ReadArtifact(hash string) ([]byte, error) {
	if p := s.ArtifactPath(hash); p != "" {
		return os.ReadFile(p)
	}
	return nil, fmt.Errorf("%q is not a sha256 artifact hash", hash)
}
