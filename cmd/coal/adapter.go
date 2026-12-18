package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/calebtonn/coal/internal/paths"
)

// adapterHooks lists the Claude Code hooks COAL installs, each with a
// timeout in seconds (#54). The hook gives up on its own a little sooner
// (hookLimits in hook.go), so the timeout is a backstop.
var adapterHooks = []struct {
	event, arg, matcher string
	timeout             int
}{
	{"SessionStart", "session-start", "", 10},
	{"UserPromptSubmit", "user-prompt-submit", "", 5},
	{"PostToolUse", "post-tool-use", "Write|Edit|MultiEdit|NotebookEdit", 5},
	{"Stop", "stop", "", 5},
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
				bin, err := hookBinary()
				if err != nil {
					return err
				}
				home := ""
				if homeFlag != "" || os.Getenv(paths.EnvHome) != "" {
					if home, err = dataHome(); err != nil {
						return err
					}
				}
				warnings, err := editSettings(settings, bin, home, install)
				if err != nil {
					return err
				}
				for _, w := range warnings {
					fmt.Fprintln(cmd.ErrOrStderr(), w)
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

// commandMarker ends every hook command COAL writes. Claude Code runs hook
// commands through sh -c (checked on 2026-12-07 with Claude Code 2.1.337 on
// Linux: $0 was /bin/sh and its parent was claude), so a trailing comment is
// inert and tells a reader of settings.json whose hook this is. Like _coal it
// is a hint; the matcher accepts commands with or without it.
const commandMarker = "# coal-managed"

// exitGuard follows every hook command. Claude Code reads exit status 2
// as "block": for UserPromptSubmit it drops the user's prompt. coal hook
// exits 0 on its own, but a Go runtime fatal error (out of memory, a
// crash in another goroutine) exits 2 before any Go code can stop it. The
// guard turns every non-zero status into 1, a non-blocking error (#54).
const exitGuard = "|| exit 1"

// hookCommand is the shell command one hook runs.
func hookCommand(bin, home, arg string) string {
	cmd := shellQuote(bin) + " hook " + arg + " " + exitGuard + " " + commandMarker
	if home != "" {
		cmd = paths.EnvHome + "=" + shellQuote(home) + " " + cmd
	}
	return cmd
}

// ownerKey is a best-effort hint stamped on every handler COAL writes. It is
// never the identity: Claude Code rewrites settings.json from its own schema
// and drops keys it does not know (anthropics/claude-code#88113, ADR-021).
const ownerKey = "_coal"

// hookBinary is the path written into hook commands and printed in MCP
// config. It is not symlink-resolved: a resolved path such as a Homebrew
// Cellar version directory breaks on upgrade. When `coal` on PATH is the
// running binary, that PATH location is used; otherwise the executable's
// own path.
func hookBinary() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	onPath, _ := exec.LookPath("coal")
	if onPath != "" {
		if abs, err := filepath.Abs(onPath); err == nil {
			onPath = abs
		}
	}
	return pickBinary(exe, onPath), nil
}

// pickBinary returns onPath when it is the same file as exe, else exe.
func pickBinary(exe, onPath string) string {
	if onPath == "" {
		return exe
	}
	a, err1 := os.Stat(exe)
	b, err2 := os.Stat(onPath)
	if err1 == nil && err2 == nil && os.SameFile(a, b) {
		return onPath
	}
	return exe
}

// shellWords splits a command line the way sh would for the shapes
// hookCommand writes: single and double quotes, backslash escapes, adjacent
// quoted pieces joined. ok is false on an unterminated quote.
func shellWords(s string) (words []string, ok bool) {
	var cur strings.Builder
	have := false
	var quote rune
	rs := []rune(s)
	for i := 0; i < len(rs); i++ {
		c := rs[i]
		switch {
		case quote == '\'':
			if c == '\'' {
				quote = 0
			} else {
				cur.WriteRune(c)
			}
		case quote == '"':
			if c == '"' {
				quote = 0
			} else if c == '\\' && i+1 < len(rs) {
				i++
				cur.WriteRune(rs[i])
			} else {
				cur.WriteRune(c)
			}
		case c == '\'' || c == '"':
			quote, have = c, true
		case c == '\\' && i+1 < len(rs):
			i++
			cur.WriteRune(rs[i])
			have = true
		case c == '#' && !have: // a comment runs to the end of the command
			i = len(rs)
		case c == ' ' || c == '\t':
			if have {
				words = append(words, cur.String())
				cur.Reset()
				have = false
			}
		default:
			cur.WriteRune(c)
			have = true
		}
	}
	if quote != 0 {
		return nil, false
	}
	if have {
		words = append(words, cur.String())
	}
	return words, true
}

func isEnvAssign(w string) bool {
	k, _, found := strings.Cut(w, "=")
	if !found || k == "" {
		return false
	}
	for i, c := range k {
		if !(c == '_' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || i > 0 && c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}

// coalHookProgram reports the program of a hook handler that is a COAL
// hook for event: its command, after optional leading NAME=value
// assignments, is `<program> hook <arg>`, optionally followed by
// `|| exit 1` (exitGuard), where the program's base name is
// coal (or is bin, the running binary, whatever it is named) and arg is the
// argument for exactly this event. Identity is the command string alone.
func coalHookProgram(h any, event, bin string) (prog string, ok bool) {
	m, isMap := h.(map[string]any)
	if !isMap {
		return "", false
	}
	cmd, _ := m["command"].(string)
	want := ""
	for _, ah := range adapterHooks {
		if ah.event == event {
			want = ah.arg
		}
	}
	if want == "" {
		return "", false
	}
	words, wok := shellWords(cmd)
	if !wok {
		return "", false
	}
	i := 0
	for i < len(words) && isEnvAssign(words[i]) {
		i++
	}
	if n := len(words); n-i == 6 && strings.Join(words[n-3:], " ") == exitGuard {
		words = words[:n-3]
	}
	if len(words)-i != 3 || words[i+1] != "hook" || words[i+2] != want || filepath.Base(words[i]) != "coal" && words[i] != bin {
		return "", false
	}
	return words[i], true
}

type progKind int

const (
	progSame    progKind = iota // the same file as the running binary
	progMissing                 // no such program on disk or PATH
	progOther                   // a different coal that exists
)

// classifyProgram says how a hook's coal program relates to bin.
func classifyProgram(prog, bin string) progKind {
	p := prog
	if !strings.Contains(p, "/") {
		found, err := exec.LookPath(p)
		if err != nil {
			return progMissing
		}
		p = found
	}
	pi, err := os.Stat(p)
	if errors.Is(err, fs.ErrNotExist) {
		return progMissing
	}
	bi, berr := os.Stat(bin)
	if err == nil && berr == nil && os.SameFile(pi, bi) {
		return progSame
	}
	if p == bin {
		return progSame
	}
	return progOther
}

// editSettings removes COAL's hooks from the settings file and, when
// install is set, adds them back, so install is idempotent. A hook is
// COAL's when its command is `[ENV=v ...] <prog> hook <its event>` with
// a program named coal (or the running binary under another name). Those whose program is bin, or no longer exists,
// are removed. Those whose program is a different coal that exists are
// kept and reported in the returned warnings, one per program. Other
// settings and hooks are kept. The content before the first change goes
// to <file>.bak, which is never overwritten, and the new file is written
// atomically.
func editSettings(path, bin, home string, install bool) (warnings []string, err error) {
	seen := map[string]bool{}
	warn := func(prog string) {
		if seen[prog] {
			return
		}
		seen[prog] = true
		warnings = append(warnings, fmt.Sprintf("warning: %s also has COAL hooks that run another coal, %s, which exists; they were kept. "+
			"Remove them with: %s adapter uninstall claude-code --settings %s (or delete them from the file by hand). "+
			"Two sets of hooks count every session twice.", path, prog, shellQuote(prog), shellQuote(path)))
	}
	return warnings, editSettingsWith(path, bin, home, install, warn)
}

func editSettingsWith(path, bin, home string, install bool, warn func(string)) error {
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
		var top any
		if err := dec.Decode(&top); err != nil {
			return fmt.Errorf("%s is not valid JSON: %w", path, err)
		}
		// Exactly one value: trailing data would be dropped on rewrite.
		if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
			return fmt.Errorf("%s is not valid JSON: unexpected data after the first value; nothing was changed", path)
		}
		obj, isObj := top.(map[string]any)
		if !isObj {
			return fmt.Errorf("%s is not a JSON object (the settings file must be {...}); nothing was changed", path)
		}
		settings = obj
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
				prog, ours := coalHookProgram(h, event, bin)
				if !ours {
					rest = append(rest, h)
					continue
				}
				if classifyProgram(prog, bin) == progOther {
					warn(prog)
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
