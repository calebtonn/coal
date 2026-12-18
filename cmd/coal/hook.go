package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"

	"github.com/calebtonn/coal/internal/app"
	"github.com/calebtonn/coal/internal/capture"
	"github.com/calebtonn/coal/internal/fold"
	"github.com/calebtonn/coal/internal/logfile"
	"github.com/calebtonn/coal/internal/manifest"
	"github.com/calebtonn/coal/internal/marker"
	"github.com/calebtonn/coal/internal/metrics"
	"github.com/calebtonn/coal/internal/queue"
	"github.com/calebtonn/coal/internal/store"
	"github.com/calebtonn/coal/internal/summarize"
)

// hookEvents maps coal hook arguments to Claude Code hook event names.
var hookEvents = map[string]string{
	"session-start":      "SessionStart",
	"user-prompt-submit": "UserPromptSubmit",
	"post-tool-use":      "PostToolUse",
	"stop":               "Stop",
	"session-end":        "SessionEnd",
}

// summarizerSkip logs the first hook skipped in this process because
// summarize.EnvSummarizer is set, so an accidental export shows up in
// coal.log.
var summarizerSkip sync.Once

// maxPayload caps hook stdin. Larger payloads are read to EOF and
// dropped, so Claude Code never blocks writing to the hook.
const maxPayload = 16 << 20

// sessionStartWait bounds how long session-start waits for the queue lock.
const sessionStartWait = time.Second

// hookLimit bounds one hook run in process (#54). run is how long the
// hook works before it gives up and exits 0; fold is how long it keeps
// taking queued events to fold. run sits below the timeout the adapter
// installs for the event (adapterHooks), so COAL stops itself first.
type hookLimit struct{ run, fold time.Duration }

// hookLimits holds the limit for each hook; tests shorten them.
var hookLimits = map[string]hookLimit{
	"session-start":      {run: 8 * time.Second, fold: 4 * time.Second},
	"user-prompt-submit": {run: 4 * time.Second, fold: 2 * time.Second},
	"post-tool-use":      {run: 4 * time.Second, fold: 2 * time.Second},
	"stop":               {run: 4 * time.Second, fold: 2 * time.Second},
	"session-end":        {run: 4 * time.Second, fold: 0},
}

func limitsFor(name string) hookLimit {
	if l, ok := hookLimits[name]; ok {
		return l
	}
	return hookLimit{run: 4 * time.Second, fold: 2 * time.Second}
}

// foldEvent folds one queued event; tests replace it to make a fold slow.
var foldEvent = fold.Apply

// hookFinished, when set, is called after a hook's work ends, even one
// the hook gave up on. Tests use it to wait for abandoned work.
var hookFinished func()

func init() {
	register(hookCmd)
	register(queueCmd)
}

// dropHookCommentArgs drops a trailing "# ..." or "|| exit 1 ..." that
// arrived as argv, so `coal hook session-start || exit 1 # coal-managed`
// works even when the hook is not run through a shell (Security L8 / macOS).
func dropHookCommentArgs(args []string) []string {
	for i, a := range args {
		if a == "#" || a == "||" {
			return args[:i]
		}
	}
	return args
}

func hookPositionalArgs(_ *cobra.Command, args []string) error {
	return cobra.ExactArgs(1)(nil, dropHookCommentArgs(args))
}

func hookCmd() *cobra.Command {
	return &cobra.Command{
		Use:       "hook <session-start|user-prompt-submit|post-tool-use|stop|session-end>",
		Short:     "Run a Claude Code hook: read its JSON on stdin and queue the event",
		Long:      "Run a Claude Code hook. It never fails the session: errors go to logs/coal.log and the hook exits 0.",
		Args:      hookPositionalArgs,
		ValidArgs: []string{"session-start", "user-prompt-submit", "post-tool-use", "stop", "session-end"},
		RunE: func(cmd *cobra.Command, args []string) error {
			args = dropHookCommentArgs(args)
			stdin := cmd.InOrStdin()
			// The opt-in summarizer runs claude -p, which is itself a
			// Claude Code session with these hooks. Capturing it would
			// queue another summarize job at its end, in a loop.
			if os.Getenv(summarize.EnvSummarizer) == "1" {
				io.Copy(io.Discard, stdin)
				summarizerSkip.Do(func() {
					if h, err := dataHome(); err == nil {
						hookLog(h, "hook %s: skipped because %s=1 (the summarizer's own session); unset it if you exported it by accident", args[0], summarize.EnvSummarizer)
					}
				})
				return nil
			}
			// Whatever happens, read stdin to EOF, never panic out, and
			// exit 0: a hook must not fail the user's session. Errors go to
			// logs/coal.log and count as hook_error in coal stats (#54).
			home, err := dataHome()
			if err != nil {
				io.Copy(io.Discard, stdin)
				// No data dir means no log file; stderr is all there is.
				fmt.Fprintf(cmd.ErrOrStderr(), "coal hook %s: cannot find the data directory, nothing was recorded: %v\n", args[0], err)
				return nil
			}
			// Marker warnings stay out of the session: they go to
			// logs/coal.log, the same place as other hook errors.
			marker.SetWarn(func(format string, args ...any) {
				hookLog(home, "marker: "+format, args...)
			})
			defer marker.SetWarn(nil)
			type result struct {
				out []byte
				err error
			}
			// Read the limits and the fold function here, not in the
			// goroutine, which may outlive this function in tests.
			lim, apply, finished := limitsFor(args[0]), foldEvent, hookFinished
			done := make(chan result, 1)
			go func() {
				var r result
				// Deferred first, so it also covers the stdin drain below.
				defer func() {
					if p := recover(); p != nil {
						r = result{err: fmt.Errorf("panic: %v\n%s", p, debug.Stack())}
					}
					done <- r
					if finished != nil {
						finished()
					}
				}()
				defer io.Copy(io.Discard, stdin)
				r.out, r.err = runHook(home, args[0], stdin, lim, apply)
			}()
			// The hook gives up before the timeout the adapter installs,
			// so Claude Code never has to kill it and the session is never
			// held longer than that. The process then exits and kills any
			// fold in progress. Its event stays queued until a fold
			// completes, so it is folded again later and nothing is lost.
			limit := lim.run
			timer := time.NewTimer(limit)
			defer timer.Stop()
			select {
			case r := <-done:
				if r.err != nil {
					hookFail(home, args[0], "%v", r.err)
				}
				if len(r.out) > 0 {
					cmd.OutOrStdout().Write(r.out)
				}
			case <-timer.C:
				hookFail(home, args[0], "gave up after %v; anything not folded stays queued for the daemon or the next hook", limit)
			}
			return nil
		},
	}
}

// runHook does the work of one hook and returns what goes on stdout.
func runHook(home, name string, stdin io.Reader, lim hookLimit, apply func(*app.App, *capture.Event) error) ([]byte, error) {
	start := time.Now()
	event, ok := hookEvents[name]
	if !ok {
		return nil, fmt.Errorf("unknown hook %q", name)
	}
	payload, err := io.ReadAll(io.LimitReader(stdin, maxPayload+1))
	if err != nil {
		return nil, err
	}
	if len(payload) > maxPayload {
		return nil, fmt.Errorf("payload over %d bytes, ignored", maxPayload)
	}
	e, err := capture.FromClaudeCode(event, payload)
	if err != nil || e == nil {
		return nil, err
	}
	// The hook runs in Claude Code's environment, so it knows which
	// CLAUDE_CONFIG_DIR holds the transcript; the drain may not.
	e.ProjectsRoot = summarize.ProjectsRoot()
	if err := queue.Enqueue(home, e); err != nil {
		return nil, err
	}
	// SessionEnd only queues (F5, ADR-016): the adapter installs it with a
	// 5 s timeout (cmd/coal/adapter.go), and it must never wait on the lock
	// or a fold. The daemon tick, the next SessionStart or coal queue drain
	// folds it.
	if e.Kind == capture.KindSessionEnd {
		return nil, nil
	}
	f := &folder{home: home, hook: true, fold: apply}
	defer f.close()
	// Folding stops taking new events after foldFor; the rest wait for
	// the daemon or the next hook (#54).
	stop := start.Add(lim.fold)
	if e.Kind != capture.KindSessionStart {
		_, _, err := queue.DrainWithin(home, f.apply, time.Now(), stop)
		return nil, err
	}

	// SessionStart folds what is queued, including the previous
	// session's end and this start, then resumes the matched manifest.
	_, busy, err := queue.DrainWithin(home, f.apply, time.Now().Add(sessionStartWait), stop)
	if err != nil {
		hookFail(home, name, "drain: %v", err)
	} else if busy {
		hookLog(home, "hook session-start: queue busy for %v; resuming from the last folded state", sessionStartWait)
	}
	a, err := f.open()
	if err != nil {
		return nil, err
	}
	m := sessionManifest(a, e)
	if m == nil {
		return nil, nil
	}
	ids, err := a.Index.IDs()
	if err != nil {
		ids = nil
	}
	out, err := capture.ResumeOutput(m, shortID(m.ID, ids))
	// Only a fresh start, a resume or a fork counts as a resume line shown
	// (#21). A compact or clear inside one session would add to the
	// denominator again. A fork is a new session that continues earlier
	// work and gets ResumedFrom set by the fold, so it counts.
	if err == nil && (e.Source == "startup" || e.Source == "resume" || e.Source == "fork") {
		metrics.Record(home, metrics.ResumeShown, map[string]any{"manifest": m.ID, "session": e.SessionRef})
	}
	return out, err
}

// sessionManifest returns the manifest the fold attached the session
// to, or a read-only match when the fold did not run.
func sessionManifest(a *app.App, e *capture.Event) *manifest.Manifest {
	var s fold.Session
	if a.Store.ReadSession(e.SessionRef, &s) == nil && s.ManifestID != "" {
		if m, err := a.Get(s.ManifestID); err == nil && (m.Status == manifest.StatusActive || m.Status == manifest.StatusPaused) {
			return m
		}
	}
	ms, _ := a.Store.List()
	return marker.Match(e.Cwd, ms)
}

// folder opens the app only when there is something to fold. Inside a
// hook it opens with deferred history, so no write runs git (ADR-014);
// the daemon or the next CLI command commits what is pending.
type folder struct {
	home string
	hook bool
	fold func(*app.App, *capture.Event) error // nil means fold.Apply
	a    *app.App
}

func (f *folder) open() (*app.App, error) {
	if f.a != nil {
		return f.a, nil
	}
	var opts []store.Option
	if f.hook {
		opts = append(opts, store.WithDeferredHistory())
	}
	a, err := app.Open(f.home, opts...)
	f.a = a
	return a, err
}

func (f *folder) apply(e *capture.Event) error {
	a, err := f.open()
	if err != nil {
		return fmt.Errorf("%w: %v", queue.ErrUnavailable, err)
	}
	if f.fold != nil {
		return f.fold(a, e)
	}
	return fold.Apply(a, e)
}

func (f *folder) close() {
	if f.a != nil {
		f.a.Close()
	}
}

func hookLog(home, format string, args ...any) {
	logfile.Printf(home, format, args...)
}

// hookFail logs a hook error and counts it as hook_error, so coal stats
// shows that capture is failing even when nobody reads the log (#54).
func hookFail(home, name, format string, args ...any) {
	hookLog(home, "hook "+name+": "+format, args...)
	metrics.Record(home, metrics.HookError, map[string]any{"hook": name})
}

func queueCmd() *cobra.Command {
	q := &cobra.Command{Use: "queue", Short: "Work with the capture queue"}
	var retry bool
	drain := &cobra.Command{
		Use:   "drain",
		Short: "Fold every queued capture event into manifests, waiting for the lock",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			home, err := dataHome()
			if err != nil {
				return err
			}
			if retry {
				n, err := queue.RetryFailed(home)
				if err != nil {
					return err
				}
				fmt.Fprintf(cmd.OutOrStdout(), "moved %d events from queue/failed back into the queue\n", n)
			}
			f := &folder{home: home}
			defer f.close()
			n, err := queue.Drain(home, f.apply, true)
			if err != nil {
				return err
			}
			failed, _ := filepath.Glob(filepath.Join(queue.Dir(home), "failed", "*.json"))
			fmt.Fprintf(cmd.OutOrStdout(), "folded %d events\n", n)
			if err := runSummarizeJobs(cmd); err != nil {
				return err
			}
			if len(failed) > 0 {
				fmt.Fprintf(cmd.ErrOrStderr(), "%d events in queue/failed; see logs/coal.log\n", len(failed))
			}
			return nil
		},
	}
	drain.Flags().BoolVar(&retry, "retry-failed", false, "move events in queue/failed back into the queue first")
	q.AddCommand(drain, pruneCmd())
	return q
}

// parseAge reads a Go duration or a number of days, such as 30d or 1.5d.
func parseAge(s string) (time.Duration, error) {
	if num, ok := strings.CutSuffix(s, "d"); ok {
		days, err := strconv.ParseFloat(num, 64)
		if err != nil || days < 0 {
			return 0, fmt.Errorf("%q is not a duration; use 30d or a Go duration such as 720h", s)
		}
		return time.Duration(days * float64(24*time.Hour)), nil
	}
	d, err := time.ParseDuration(s)
	if err != nil || d < 0 {
		return 0, fmt.Errorf("%q is not a duration; use 30d or a Go duration such as 720h", s)
	}
	return d, nil
}

// pruneCmd is coal queue prune. It moves, never deletes.
func pruneCmd() *cobra.Command {
	var failed bool
	age := "30d"
	cmd := &cobra.Command{
		Use:   "prune --failed [--older-than <duration>]",
		Short: "Move old events from queue/failed/ to trash/ (nothing is deleted)",
		Long: "Events that could not be folded wait in queue/failed/ until you retry or prune them.\n" +
			"Each holds up to 8,000 characters of a prompt and of an assistant message, with\n" +
			"credentials already redacted when the event was written by a version that has the\n" +
			"redactor; older files may still hold them. prune moves the files older than the\n" +
			"duration (a Go duration or days, such as 30d, the default) to trash/ and prints how\n" +
			"many it moved. A file's age is its last modification, which is when the event was\n" +
			"captured. Empty trash/ yourself when you are sure.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if !failed {
				return errors.New("say what to prune: --failed")
			}
			d, err := parseAge(age)
			if err != nil {
				return err
			}
			home, err := dataHome()
			if err != nil {
				return err
			}
			n, err := queue.PruneFailed(home, d, time.Now())
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "moved %d events from queue/failed to trash\n", n)
			return nil
		},
	}
	cmd.Flags().BoolVar(&failed, "failed", false, "prune events in queue/failed/")
	cmd.Flags().StringVar(&age, "older-than", age, "only events older than this (a Go duration or days, such as 30d)")
	return cmd
}

// runSummarizeJobs runs opt-in summarizer jobs (ADR-016). Only this
// command and the daemon run them; hooks never do.
func runSummarizeJobs(cmd *cobra.Command) error {
	a, _, err := openApp("")
	if err != nil {
		return err
	}
	defer a.Close()
	r, err := summarize.RunJobs(cmd.Context(), a)
	if err != nil {
		return err
	}
	if r.Done+r.Skipped+r.Failed > 0 {
		fmt.Fprintf(cmd.OutOrStdout(), "summarized %d sessions, skipped %d the model recorded itself, %d failed\n", r.Done, r.Skipped, r.Failed)
	}
	if r.Busy {
		fmt.Fprintln(cmd.ErrOrStderr(), "summarize jobs are running elsewhere")
	}
	return nil
}
