package main

import (
	"errors"
	"fmt"
	"mime"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/spf13/cobra"
)

// opener starts a command without waiting for it. Tests replace it.
var opener = func(name string, args ...string) error {
	return exec.Command(name, args...).Start()
}

// openCommand returns the OS default-handler command for path.
func openCommand(goos, path string) (string, []string) {
	switch goos {
	case "darwin":
		return "open", []string{path}
	case "windows":
		return "cmd", []string{"/c", "start", "", path}
	}
	return "xdg-open", []string{path}
}

// viewCopy copies a stored body to tmp/<hex8>-<title> in the data
// directory and returns that path. Viewers get the copy, never the
// content-addressed original, and the name carries an extension so the
// default handler knows the type. tmp/ is scratch; the store's history
// covers only manifests/ and sessions/.
//
// The title's own extension is kept only when it is on safeExt, a list
// of extensions that are shown rather than run, and the MIME type lists
// it too. Anything else, known or not, is not trusted: a runnable
// extension is cut off, and the name gets the MIME type's extension if
// that is on safeExt, else .txt for a text/ type, else .bin. So the name
// never ends in an extension outside safeExt, except .bin.
func viewCopy(home, body, title, mimeType string) (string, error) {
	name := sanitize(title)
	ext := strings.ToLower(filepath.Ext(name))
	if allowed, _ := mime.ExtensionsByType(mimeType); !safeExt[ext] || !slices.Contains(allowed, ext) {
		if runnable[ext] {
			name = strings.TrimSuffix(name, filepath.Ext(name))
		}
		if name = strings.Trim(name, ".-"); name == "" {
			name = "artifact"
		}
		name += extFor(mimeType)
	}
	hex := filepath.Base(body)
	dst := filepath.Join(home, "tmp", hex[:min(8, len(hex))]+"-"+name)
	data, err := os.ReadFile(body)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return "", err
	}
	// A fresh copy each time, so edits made in a viewer do not stick.
	f, err := os.CreateTemp(filepath.Dir(dst), ".open-*")
	if err != nil {
		return "", err
	}
	_, err = f.Write(data)
	if err = errors.Join(err, f.Close()); err == nil {
		err = os.Rename(f.Name(), dst)
	}
	if err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return dst, nil
}

// sanitize keeps letters, digits, '.', '-' and '_' from a title, turns
// runs of anything else into one '-', and never returns a hidden or
// empty name.
func sanitize(title string) string {
	var b strings.Builder
	dash := false
	for _, r := range title {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '.' || r == '-' || r == '_' {
			b.WriteRune(r)
			dash = false
		} else if !dash {
			b.WriteByte('-')
			dash = true
		}
	}
	s := strings.Trim(b.String(), ".-")
	if r := []rune(s); len(r) > 80 {
		s = string(r[:80])
	}
	if s == "" {
		return "artifact"
	}
	return s
}

// runnable extensions are never handed to the default handler, which may
// run them instead of showing them.
var runnable = map[string]bool{
	".desktop": true, ".sh": true, ".bash": true, ".zsh": true, ".command": true, ".tool": true, ".app": true,
	".exe": true, ".bat": true, ".cmd": true, ".com": true, ".ps1": true, ".msi": true, ".scr": true,
	".jar": true, ".appimage": true, ".run": true, ".deb": true, ".rpm": true, ".pkg": true, ".dmg": true,
	".js": true, ".mjs": true, ".cjs": true, ".jse": true, ".vbs": true, ".vbe": true, ".wsf": true, ".wsh": true, ".hta": true,
	".reg": true, ".lnk": true, ".url": true,
	".py": true, ".pyw": true, ".pyz": true, ".pyc": true, ".rb": true, ".rbw": true, ".pl": true, ".php": true,
	".lua": true, ".tcl": true, ".applescript": true, ".scpt": true,
}

// safeExt lists the extensions a copy may end in: the html, doc, data
// and image types COAL classifies, and the code types that are shown
// rather than run (internal/store fileTypes). Scripts and .ts, which
// some systems read as video (#22), are not on it.
var safeExt = map[string]bool{}

func init() {
	for e := range strings.FieldsSeq("html htm md markdown txt rst json csv yaml yml xml tsv png jpg jpeg gif svg webp " +
		"go tsx jsx rs java kt c h cc cpp hpp cs swift css scss sql svelte vue toml") {
		safeExt["."+e] = true
	}
}

// extFor picks a file extension for a MIME type, preferring the common
// one. An extension not on safeExt, or none, gives ".txt" for a text/
// type and ".bin" for any other.
func extFor(mimeType string) string {
	if ext := extForType(mimeType); safeExt[ext] {
		return ext
	}
	if base, _, err := mime.ParseMediaType(mimeType); err == nil && strings.HasPrefix(base, "text/") {
		return ".txt"
	}
	return ".bin"
}

func extForType(mimeType string) string {
	exts, _ := mime.ExtensionsByType(mimeType)
	for _, pref := range []string{".html", ".txt", ".md", ".json", ".jpg", ".svg"} {
		if slices.Contains(exts, pref) {
			return pref
		}
	}
	if len(exts) > 0 {
		return exts[0]
	}
	return ""
}

func openCmd() *cobra.Command {
	var n int
	cmd := &cobra.Command{
		Use:   "open <id>",
		Short: "Open a copy of an artifact with the default application",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, id, err := openApp(args[0])
			if err != nil {
				return err
			}
			defer a.Close()
			m, err := a.Get(id)
			if err != nil {
				return err
			}
			if len(m.Artifacts) == 0 {
				return fmt.Errorf("manifest %s has no artifacts", id)
			}
			if n < 1 || n > len(m.Artifacts) {
				return fmt.Errorf("manifest %s has %d artifacts; --artifact takes 1 to %d", id, len(m.Artifacts), len(m.Artifacts))
			}
			art := m.Artifacts[n-1]
			if art.Skipped != "" {
				return fmt.Errorf("artifact %d (%s) has no stored body: %s", n, art.Title, art.Skipped)
			}
			path := a.Store.ArtifactPath(art.Hash)
			if path == "" {
				return fmt.Errorf("artifact %d has an invalid hash %q", n, art.Hash)
			}
			// Refuse a body that no longer matches its hash (#57).
			f, err := a.Store.OpenArtifact(art.Hash)
			if err != nil {
				return fmt.Errorf("artifact %d (%s): %w", n, art.Title, err)
			}
			f.Close()
			cleanOpenCopies(a.Store.Dir(), openCopyAge, time.Now())
			if path, err = viewCopy(a.Store.Dir(), path, art.Title, art.MIME); err != nil {
				return fmt.Errorf("artifact %d (%s): %w", n, art.Title, err)
			}
			name, cargs := openCommand(runtime.GOOS, path)
			if err := opener(name, cargs...); err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
			fmt.Fprintln(cmd.OutOrStdout(), path)
			return nil
		},
	}
	cmd.Flags().IntVar(&n, "artifact", 1, "which artifact to open, counting from 1 in manifest order")
	return cmd
}
