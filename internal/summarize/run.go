package summarize

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/calebtonn/coal/internal/capture"
	"github.com/calebtonn/coal/internal/secrets"
)

// Config is config.summarizer: an opt-in headless model call over the
// transcript (ADR-016). It is a call the user configured; nothing else
// in COAL calls a model.
type Config struct {
	Command            []string `json:"command"`
	TimeoutSeconds     int      `json:"timeoutSeconds"`
	MaxTranscriptBytes int64    `json:"maxTranscriptBytes"`

	// WorkRoot holds the empty working directory made for each run.
	// RunJobs sets it to the data dir's tmp/; empty means os.TempDir.
	WorkRoot string `json:"-"`
}

// EnvSummarizer is set to 1 in the summarizer's environment. A summarizer
// such as `claude -p` is itself a Claude Code session with the user's
// hooks, so coal hook exits at once when it sees this, and the run never
// queues another summarize job (Fable review M11, R1).
const EnvSummarizer = "COAL_SUMMARIZER"

// Defaults for unset Config fields.
const (
	DefaultTimeoutSeconds     = 120
	DefaultMaxTranscriptBytes = 400_000
	maxOutput                 = 64 << 10
)

// Prompt goes on stdin ahead of the transcript.
const Prompt = `You are writing a short entry in the user's record of work. Below is the end of a Claude Code session transcript, one JSON object per line. Read it and reply with exactly two lines and nothing else:
Summary: <one or two plain sentences on what was done in this session>
Next step: <the next concrete action, or "none">

Transcript:
`

// EnvAllowCustom, set to 1 in the environment of the process that runs
// summarize jobs (the daemon or coal queue drain), allows a summarizer
// command other than the fixed claude form. It is read from the
// environment on purpose, never from config.json, which a model with
// file-edit access can change (#56).
const EnvAllowCustom = "COAL_ALLOW_CUSTOM_SUMMARIZER"

// modelName is what --model may carry: a model id or alias, no flags.
var modelName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:\[\]-]*$`)

// checkCommand accepts only `claude` with the flags that make it print
// one answer and exit: -p or --print, --output-format text|json, and
// --model <name>. Any other program or flag (a shell, --settings,
// --mcp-config, --dangerously-skip-permissions) is refused unless
// EnvAllowCustom is set (#56).
func checkCommand(cmd []string) error {
	if os.Getenv(EnvAllowCustom) == "1" {
		return nil
	}
	refuse := func(what string) error {
		return fmt.Errorf("config.json summarizer: %s is not allowed; the command must be claude -p with at most --output-format text|json and --model <name>. "+
			"To run another command, set %s=1 in the environment of coal serve or coal queue drain (not in config.json)", what, EnvAllowCustom)
	}
	if cmd[0] != "claude" { // a bare name, found on the PATH of the process that runs jobs
		return refuse(fmt.Sprintf("the program %q", cmd[0]))
	}
	print := false
	for i := 1; i < len(cmd); i++ {
		switch a := cmd[i]; a {
		case "-p", "--print":
			print = true
		case "--output-format":
			if i+1 >= len(cmd) || (cmd[i+1] != "text" && cmd[i+1] != "json") {
				return refuse("--output-format without text or json")
			}
			i++
		case "--model":
			if i+1 >= len(cmd) || !modelName.MatchString(cmd[i+1]) {
				return refuse("--model without a plain model name")
			}
			i++
		default:
			return refuse(fmt.Sprintf("the argument %q", a))
		}
	}
	if !print {
		return refuse("claude without -p")
	}
	return nil
}

// checkConfigFile refuses a config.json that someone other than the
// owner of the process could have written: a summarizer runs a program,
// so the file that names it must be the user's alone (#56).
func checkConfigFile(path string) error {
	fi, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file, so its summarizer is not run", path)
	}
	if fi.Mode().Perm()&0o022 != 0 {
		return fmt.Errorf("%s can be written by group or others (mode %v), so its summarizer is not run; chmod 600 it", path, fi.Mode().Perm())
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok && int(st.Uid) != os.Getuid() {
		return fmt.Errorf("%s belongs to another user, so its summarizer is not run", path)
	}
	return nil
}

// lockdownArgs follow the fixed claude form: no built-in tools and no MCP
// servers from the user's settings, so a prompt injection inside the
// transcript cannot make the summarizer read files or reach the network
// beyond its own model call (#56).
var lockdownArgs = []string{"--tools", "", "--strict-mcp-config"}

// Prepare checks a loaded config before RunJobs runs it (#56): the
// command must be the fixed claude form unless EnvAllowCustom is set in
// this process's environment, and config.json must be a regular file of
// the user's that group and others cannot write. For the fixed form it
// resolves claude on PATH once, so the program logged is the program run,
// and adds lockdownArgs. It returns the program path.
func (c *Config) Prepare(home string) (string, error) {
	if err := checkConfigFile(filepath.Join(home, "config.json")); err != nil {
		return "", err
	}
	if err := checkCommand(c.Command); err != nil {
		return "", err
	}
	if c.Command[0] != "claude" {
		return c.Command[0], nil // a custom command the user allowed
	}
	prog, err := exec.LookPath("claude")
	if err != nil {
		return "", fmt.Errorf("summarizer: %w", err)
	}
	c.Command = append(append([]string{prog}, c.Command[1:]...), lockdownArgs...)
	return prog, nil
}

// LoadConfig reads config.summarizer from home/config.json. It returns
// nil when the file or the key is missing, null or false. It only parses:
// the fold calls it to decide whether to queue a job. RunJobs calls
// Prepare before anything runs (#56).
func LoadConfig(home string) (*Config, error) {
	b, err := os.ReadFile(filepath.Join(home, "config.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	var raw struct {
		Summarizer json.RawMessage `json:"summarizer"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, fmt.Errorf("config.json: %w", err)
	}
	s := bytes.TrimSpace(raw.Summarizer)
	if len(s) == 0 || string(s) == "null" || string(s) == "false" {
		return nil, nil
	}
	var c Config
	if err := json.Unmarshal(s, &c); err != nil {
		return nil, fmt.Errorf("config.json summarizer: %w", err)
	}
	if len(c.Command) == 0 || c.Command[0] == "" {
		return nil, errors.New("config.json summarizer: command must name a program")
	}
	if c.TimeoutSeconds <= 0 {
		c.TimeoutSeconds = DefaultTimeoutSeconds
	}
	if c.MaxTranscriptBytes <= 0 {
		c.MaxTranscriptBytes = DefaultMaxTranscriptBytes
	}
	return &c, nil
}

// ErrNoResult means the summarizer ran but gave nothing usable. Errors
// from Run never carry transcript text, so they are safe to log.
var ErrNoResult = errors.New("summarizer output had no Summary line")

// Run starts cfg.Command with no shell, writes Prompt and the tail of the
// transcript to its stdin, and parses "Summary:" and "Next step:" from
// its stdout. The transcript never goes on the command line. A non-zero
// exit, a timeout or output without a summary is an error.
func Run(ctx context.Context, cfg *Config, transcriptPath string) (summary, nextStep string, err error) {
	body, err := tail(transcriptPath, cfg.MaxTranscriptBytes)
	if err != nil {
		return "", "", fmt.Errorf("reading transcript: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(cfg.TimeoutSeconds)*time.Second)
	defer cancel()
	// Run in a fresh empty directory, so no project marker or context
	// matches the summarizer's own session.
	if cfg.WorkRoot != "" {
		if err := os.MkdirAll(cfg.WorkRoot, 0o700); err != nil {
			return "", "", err
		}
	}
	work, err := os.MkdirTemp(cfg.WorkRoot, "summarizer-*")
	if err != nil {
		return "", "", err
	}
	defer os.RemoveAll(work)
	cmd := exec.CommandContext(ctx, cfg.Command[0], cfg.Command[1:]...)
	cmd.Dir = work
	cmd.Env = append(childEnv(os.Environ()), EnvSummarizer+"=1")
	cmd.Stdin = io.MultiReader(strings.NewReader(Prompt), bytes.NewReader(redactTranscript(body)))
	var out limited
	cmd.Stdout, cmd.Stderr = &out, io.Discard
	// Kill the whole process group, so a child that holds stdout open
	// cannot outlive the timeout.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 2 * time.Second
	err = cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		return "", "", fmt.Errorf("summarizer timed out after %ds", cfg.TimeoutSeconds)
	}
	if err != nil {
		return "", "", fmt.Errorf("summarizer %s: %w", filepath.Base(cfg.Command[0]), err)
	}
	summary, nextStep = parseOutput(out.Bytes())
	if summary == "" {
		return "", "", ErrNoResult
	}
	return summary, nextStep, nil
}

// envKeep lists the variables a summarizer inherits; envKeepPrefix the
// prefixes. Everything else, such as GITHUB_TOKEN or AWS_*, is dropped
// (#56). claude needs HOME and USER to find its login, PATH to start, the
// proxy and CA settings to reach the API, and ANTHROPIC_* or CLAUDE_* when
// the user signs in with an API key or a custom config dir.
var (
	envKeep = map[string]bool{
		"HOME": true, "PATH": true, "USER": true, "LOGNAME": true, "SHELL": true, "TMPDIR": true,
		"LANG": true, "LC_ALL": true, "LC_CTYPE": true, "TZ": true, "TERM": true,
		"XDG_CONFIG_HOME": true, "XDG_DATA_HOME": true, "XDG_CACHE_HOME": true, "XDG_RUNTIME_DIR": true,
		"HTTPS_PROXY": true, "HTTP_PROXY": true, "NO_PROXY": true, "https_proxy": true, "http_proxy": true, "no_proxy": true,
		"NODE_EXTRA_CA_CERTS": true, "SSL_CERT_FILE": true, "SSL_CERT_DIR": true,
	}
	envKeepPrefix = []string{"ANTHROPIC_", "CLAUDE_"}
)

// childEnv keeps only the allowed variables from env.
func childEnv(env []string) []string {
	var out []string
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		keep := envKeep[k]
		for _, p := range envKeepPrefix {
			keep = keep || strings.HasPrefix(k, p)
		}
		if keep {
			out = append(out, kv)
		}
	}
	return out
}

// redactTranscript redacts credentials in the transcript before it goes to
// the summarizer command, which is a model call the user configured. There
// is no raw option. Each JSON line is decoded, every string in it is
// redacted and the line is encoded again, so the redaction cannot break
// the JSON; a line that is not JSON is redacted as text.
func redactTranscript(b []byte) []byte {
	var out bytes.Buffer
	for _, line := range bytes.SplitAfter(b, []byte("\n")) {
		trim := bytes.TrimRight(line, "\r\n")
		if len(bytes.TrimSpace(trim)) == 0 {
			out.Write(line)
			continue
		}
		var v any
		dec := json.NewDecoder(bytes.NewReader(trim))
		dec.UseNumber()
		if err := dec.Decode(&v); err == nil && !dec.More() {
			v = redactJSON(v)
			if enc, err := json.Marshal(v); err == nil {
				out.Write(enc)
				out.WriteString(string(line[len(trim):]))
				continue
			}
		}
		out.WriteString(secrets.Redact(string(trim)))
		out.WriteString(string(line[len(trim):]))
	}
	return out.Bytes()
}

func redactJSON(v any) any {
	switch x := v.(type) {
	case string:
		return secrets.Redact(x)
	case []any:
		for i := range x {
			x[i] = redactJSON(x[i])
		}
	case map[string]any:
		for k, e := range x {
			x[k] = redactJSON(e)
		}
	}
	return v
}

// parseOutput takes the first "Summary:" and "Next step:" lines, case
// insensitive, ignoring markdown bold and bullets. Everything else is
// ignored. "none" as a next step means no next step.
func parseOutput(b []byte) (summary, nextStep string) {
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		l := strings.TrimLeft(strings.TrimSpace(sc.Text()), "-*> ")
		l = strings.Replace(l, ":**", ":", 1)
		key, val, ok := strings.Cut(l, ":")
		if !ok {
			continue
		}
		val = Cut(strings.Trim(val, " *"), capture.MaxStateSummary)
		switch k := strings.ToLower(strings.TrimSpace(key)); {
		case k == "summary" && summary == "":
			summary = val
		case (k == "next step" || k == "next") && nextStep == "":
			if !strings.EqualFold(strings.Trim(val, `".`), "none") {
				nextStep = val
			}
		}
	}
	return summary, nextStep
}

// tail returns at most max bytes from the end of path, starting after
// the first partial line when it had to cut.
func tail(path string, max int64) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, errors.New("transcript is not a regular file")
	}
	off := int64(0)
	if max > 0 && fi.Size() > max {
		off = fi.Size() - max
	}
	b := make([]byte, fi.Size()-off)
	n, err := f.ReadAt(b, off)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	b = b[:n]
	if off > 0 {
		if i := bytes.IndexByte(b, '\n'); i >= 0 {
			b = b[i+1:]
		} else {
			b = nil
		}
	}
	return b, nil
}

// limited keeps the first maxOutput bytes and drops the rest.
type limited struct{ bytes.Buffer }

func (l *limited) Write(p []byte) (int, error) {
	if room := maxOutput - l.Len(); room > 0 {
		l.Buffer.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}
