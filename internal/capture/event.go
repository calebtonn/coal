// Package capture holds the capture contract (ADR-011): the events that
// tool adapters drop into the queue, and the Claude Code translation.
package capture

import "github.com/calebtonn/coal/internal/secrets"

// Tool names.
const ToolClaudeCode = "claude-code"

// Event kinds.
const (
	KindSessionStart = "sessionStart"
	KindPrompt       = "prompt"
	KindFileWritten  = "fileWritten"
	KindTurnEnd      = "turnEnd"
	KindSessionEnd   = "sessionEnd"
)

// MaxText caps Prompt and LastAssistantMessage, in characters.
const MaxText = 8000

// Event is one captured lifecycle event. One event is one queue file.
type Event struct {
	ID                   string `json:"id"`
	At                   string `json:"at"`
	Tool                 string `json:"tool"`
	SessionRef           string `json:"sessionRef"`
	Cwd                  string `json:"cwd"`
	Kind                 string `json:"kind"`
	Model                string `json:"model,omitempty"`
	Prompt               string `json:"prompt,omitempty"`
	Path                 string `json:"path,omitempty"`
	LastAssistantMessage string `json:"lastAssistantMessage,omitempty"`
	TranscriptPath       string `json:"transcriptPath,omitempty"`
	Reason               string `json:"reason,omitempty"`
	Source               string `json:"source,omitempty"`
	// ProjectsRoot is where the tool keeps its transcripts, as the hook
	// saw it. A drain may run with a different environment.
	ProjectsRoot string `json:"projectsRoot,omitempty"`
}

// Redact replaces credentials in the event's free text, Prompt and
// LastAssistantMessage, with "[redacted: <rule>]". Identifiers are left
// alone. It runs in FromClaudeCode before the text is capped, and in
// queue.Enqueue for every producer.
func (e *Event) Redact() {
	e.Prompt = secrets.Redact(e.Prompt)
	e.LastAssistantMessage = secrets.Redact(e.LastAssistantMessage)
}

// truncate cuts s to at most n characters, never inside a redaction marker.
func truncate(s string, n int) string { return secrets.Cut(s, n) }

// headTail keeps the first and last n/2 characters of s, joined by a
// marked gap, so the end of a long message survives the cap. A cut never
// falls inside a redaction marker.
func headTail(s string, n int) string {
	if len([]rune(s)) <= n {
		return s
	}
	return secrets.Cut(s, n/2) + "\n…\n" + secrets.Tail(s, n/2)
}

// trimWords cuts s to at most n characters, on a word boundary when one
// exists in the kept part, and never inside a redaction marker.
func trimWords(s string, n int) string { return secrets.CutWords(s, n) }
