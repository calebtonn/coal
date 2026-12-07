package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/calebtonn/coal/internal/paths"
)

// adapterHooks lists the Claude Code hooks COAL installs.
var adapterHooks = []struct {
	event, arg, matcher string
	timeout             int
}{
	{"SessionStart", "session-start", "", 0},
	{"UserPromptSubmit", "user-prompt-submit", "", 0},
	{"PostToolUse", "post-tool-use", "Write|Edit|MultiEdit|NotebookEdit", 0},
	{"Stop", "stop", "", 0},
	{"SessionEnd", "session-end", "", 5},
}

func init() { register(adapterCmd) }

func adapterCmd() *cobra.Command {
	ad := &cobra.Command{Use: "adapter", Short: "Install or remove tool adapters"}
	for _, install := range []bool{true, false} {
		var settings string
		use, short := "uninstall claude-code --settings <file>", "Remove the COAL hooks from a Claude Code settings file"
		if install {
			use, short = "install claude-code --settings <file>", "Add the COAL hooks to a Claude Code settings file"
		}
		c := &cobra.Command{
			Use:   use,
			Short: short,
			Args:  cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				if args[0] != "claude-code" {
					return fmt.Errorf("unknown adapter %q; the POC has claude-code only", args[0])
				}
				if settings == "" {
					return errors.New("--settings is required in the POC, so COAL never edits ~/.claude/ on its own")
				}
				bin, err := os.Executable()
				if err != nil {
					return err
				}
				if r, err := filepath.EvalSymlinks(bin); err == nil {
					bin = r
				}
				home := ""
				if homeFlag != "" || os.Getenv(paths.EnvHome) != "" {
					if home, err = dataHome(); err != nil {
						return err
					}
				}
				if err := editSettings(settings, bin, home, install); err != nil {
					return err
				}
				verb := "removed COAL hooks from"
				if install {
					verb = "installed COAL hooks in"
				}
				fmt.Fprintf(cmd.OutOrStdout(), "%s %s\n", verb, settings)
				return nil
			},
		}
		c.Flags().StringVar(&settings, "settings", "", "Claude Code settings file to edit (required)")
		ad.AddCommand(c)
	}
	return ad
}

// shellQuote quotes s for bash when it holds anything but safe characters.
func shellQuote(s string) string {
	if s != "" && strings.Trim(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789/._-+=:,@") == "" {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// hookCommand is the shell command one hook runs.
func hookCommand(bin, home, arg string) string {
	cmd := shellQuote(bin) + " hook " + arg
	if home != "" {
		cmd = paths.EnvHome + "=" + shellQuote(home) + " " + cmd
	}
	return cmd
}

// ownerKey marks a hook handler COAL wrote. Claude Code ignores keys it
// does not know. It is how install and uninstall find COAL's own entries
// after the binary moved, without matching other tools' hooks.
const ownerKey = "_coal"

// isOurs reports whether a hook handler is one COAL installed: it carries
// the ownerKey marker, or, for a handler written before the marker
// existed, its command runs this binary bin by its exact path as
// `[COAL_HOME=...] <bin> hook <event>`. A program that is merely named
// coal is not ours.
func isOurs(h any, bin string) bool {
	m, ok := h.(map[string]any)
	if !ok {
		return false
	}
	if v, _ := m[ownerKey].(bool); v {
		return true
	}
	c, _ := m["command"].(string)
	for _, ah := range adapterHooks {
		prog, _, found := strings.Cut(c+" ", " hook "+ah.arg+" ")
		if !found {
			continue
		}
		if q := shellQuote(bin); prog == q || strings.HasSuffix(prog, " "+q) {
			return true
		}
	}
	return false
}

// editSettings removes this binary's hooks from the settings file and,
// when install is set, adds them back, so install is idempotent. Other
// settings and hooks are kept. The content before the first change goes
// to <file>.bak, which is never overwritten, and the new file is written
// atomically.
func editSettings(path, bin, home string, install bool) error {
	// A settings file that is a symlink (a dotfiles manager) is edited
	// where it points; the link stays. A dangling link is an error, not a
	// reason to replace it with a regular file.
	if fi, err := os.Lstat(path); err == nil && fi.Mode()&fs.ModeSymlink != 0 {
		resolved, err := filepath.EvalSymlinks(path)
		if err != nil {
			return fmt.Errorf("%s is a symlink that cannot be followed: %w", path, err)
		}
		path = resolved
	}
	old, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	// New files and directories are private; an existing file keeps its mode.
	mode := fs.FileMode(0o600)
	if fi, err := os.Stat(path); err == nil {
		mode = fi.Mode().Perm()
	}
	settings := map[string]any{}
	if len(bytes.TrimSpace(old)) > 0 {
		dec := json.NewDecoder(bytes.NewReader(old))
		dec.UseNumber() // numbers go back out as written, not through float64
		if err := dec.Decode(&settings); err != nil {
			return fmt.Errorf("%s is not valid JSON: %w", path, err)
		}
	}
	hooks, _ := settings["hooks"].(map[string]any)
	if hooks == nil {
		if _, exists := settings["hooks"]; exists {
			return fmt.Errorf("%s: \"hooks\" is not an object", path)
		}
		hooks = map[string]any{}
	}
	if install {
		for _, h := range adapterHooks {
			if v, exists := hooks[h.event]; exists {
				if _, ok := v.([]any); !ok {
					return fmt.Errorf("%s: hooks.%s is not an array, so COAL cannot add to it; fix or remove it and run install again (file unchanged)", path, h.event)
				}
			}
		}
	}
	for event, v := range hooks {
		groups, ok := v.([]any)
		if !ok {
			continue
		}
		var keep []any
		for _, g := range groups {
			gm, ok := g.(map[string]any)
			hs, _ := gm["hooks"].([]any)
			if !ok || hs == nil {
				keep = append(keep, g)
				continue
			}
			var rest []any
			for _, h := range hs {
				if !isOurs(h, bin) {
					rest = append(rest, h)
				}
			}
			if len(rest) > 0 {
				gm["hooks"] = rest
				keep = append(keep, gm)
			}
		}
		if len(keep) == 0 {
			delete(hooks, event)
		} else {
			hooks[event] = keep
		}
	}
	if install {
		for _, h := range adapterHooks {
			handler := map[string]any{"type": "command", "command": hookCommand(bin, home, h.arg), ownerKey: true}
			if h.timeout > 0 {
				handler["timeout"] = h.timeout
			}
			group := map[string]any{"hooks": []any{handler}}
			if h.matcher != "" {
				group["matcher"] = h.matcher
			}
			groups, _ := hooks[h.event].([]any)
			hooks[h.event] = append(groups, group)
		}
	}
	if len(hooks) == 0 {
		delete(settings, "hooks")
	} else {
		settings["hooks"] = hooks
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(settings); err != nil {
		return err
	}
	data := buf.Bytes()
	if bytes.Equal(data, old) {
		return nil
	}
	// Keep the first .bak: it holds the settings from before COAL.
	if _, err := os.Stat(path + ".bak"); old != nil && errors.Is(err, fs.ErrNotExist) {
		// The copy is never looser than the file it came from.
		if err := writeFileAtomic(path+".bak", old, mode); err != nil {
			return err
		}
	}
	return writeFileAtomic(path, data, mode)
}

// writeFileAtomic writes data to path through a temp file in the same
// directory, synced before the rename, with permissions mode. Missing
// parent directories are created 0700; existing ones are left alone.
func writeFileAtomic(path string, data []byte, mode fs.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*.tmp") // created 0600
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Chmod(mode)
	}
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		os.Remove(f.Name())
		return err
	}
	if d, derr := os.Open(dir); derr == nil { // make the rename durable; best effort
		d.Sync()
		d.Close()
	}
	return nil
}
