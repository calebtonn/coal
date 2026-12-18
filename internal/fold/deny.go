package fold

import (
	"bytes"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// sniffBytes is how much of a file is read to look for a NUL byte (F4).
const sniffBytes = 8192

var denyDirs = map[string]bool{
	"node_modules": true, "vendor": true, "dist": true, "build": true, ".next": true,
	"target": true, ".nuxt": true, ".svelte-kit": true, "__pycache__": true, ".venv": true,
	"venv": true, ".tox": true, ".cache": true, "coverage": true, ".turbo": true,
	".parcel-cache": true, ".gradle": true, "out": true,
}

// denyJunk are minified, map and lockfile names, matched with path.Match
// against the lower-cased base name.
var denyJunk = []string{
	"*.min.js", "*.min.css", "*.map", "go.sum", "package-lock.json", "yarn.lock",
	"pnpm-lock.yaml", "cargo.lock", "poetry.lock", "pipfile.lock", "composer.lock",
	"gemfile.lock", "flake.lock", "*.lock",
}

var denyBinaryExts = map[string]bool{}

func init() {
	for _, e := range strings.Fields(`.sqlite .sqlite3 .db .db-shm .db-wal .exe .dll .dylib .so .o .a .obj
		.class .pyc .pyo .wasm .bin .png .jpg .jpeg .gif .webp .bmp .ico .tiff .tif .heic .avif
		.mp3 .mp4 .wav .ogg .flac .mov .avi .mkv .webm .pdf .zip .tar .gz .tgz .bz2 .xz .7z .rar
		.zst .dmg .pkg .deb .rpm .ttf .otf .woff .woff2 .eot`) {
		denyBinaryExts[e] = true
	}
}

// denySecrets are likely credential file names, matched with path.Match.
var denySecrets = []string{
	".env", ".env.*", "*.env", ".envrc", "*.pem", "*.key", "*.p12", "*.pfx", "*.jks",
	"*.keystore", "*.p8", "*.kdbx", "*.ovpn", "*.gpg", "*.asc", "id_rsa*", "id_ed25519*",
	"id_ecdsa*", "id_dsa*", ".netrc", "_netrc", ".npmrc", ".pypirc", ".git-credentials",
	".pgpass", "kubeconfig", "terraform.tfvars", "*.tfvars", "*.tfstate",
	"*.tfstate.backup", "service-account*.json", "*credentials*",
}

func matchAny(patterns []string, name string) bool {
	for _, p := range patterns {
		if ok, _ := path.Match(p, name); ok {
			return true
		}
	}
	return false
}

// denied reports whether the built-in denylist rejects a written file
// (ADR-022). orig is the path as written, real the symlink-resolved path;
// both are checked, so a link to a denied file or directory is skipped.
// Directory segments count only below the project root. Secret names
// always apply; junk dirs, lockfiles and binary extensions apply to the
// default policy only, since an explicit captureExtensions list is the
// user's own choice.
func denied(root, orig, real string, byDefault bool) bool {
	roots := []string{root}
	if r, err := filepath.EvalSymlinks(root); err == nil && r != root {
		roots = append(roots, r)
	}
	for _, p := range []string{orig, real} {
		name := strings.ToLower(filepath.Base(p))
		if matchAny(denySecrets, name) {
			return true
		}
		if byDefault && (matchAny(denyJunk, name) || denyBinaryExts[filepath.Ext(name)]) {
			return true
		}
		rel, ok := relInside(roots, p)
		if !ok || !byDefault {
			continue
		}
		segs := strings.Split(strings.ToLower(filepath.ToSlash(rel)), "/")
		for _, d := range segs[:len(segs)-1] {
			if denyDirs[d] {
				return true
			}
		}
	}
	return false
}

func relInside(roots []string, p string) (string, bool) {
	for _, r := range roots {
		rel, err := filepath.Rel(r, p)
		if err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return rel, true
		}
	}
	return "", false
}

// binaryContent reports whether the first sniffBytes of the file hold a
// NUL byte. An unreadable file counts as binary.
func binaryContent(p string) bool {
	f, err := os.Open(p)
	if err != nil {
		return true
	}
	defer f.Close()
	buf := make([]byte, sniffBytes)
	n, _ := f.Read(buf)
	return bytes.IndexByte(buf[:n], 0) >= 0
}
