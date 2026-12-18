package capture

import (
	"regexp"
	"strings"
	"unicode"
)

// Record text (intent, state, questions, artifact titles) is written by
// models that may have read hostile pages, and by any MCP client. Before
// COAL shows it to a model or a terminal it is cleaned with CleanText
// and, in the model's context, set inside a RecordOpen/RecordClose block
// that says it is data, not instructions (#52).
const (
	RecordOpen  = `<coal-record untrusted="true">`
	RecordClose = `</coal-record>`
)

var (
	// ANSI CSI and OSC sequences; a lone ESC is removed with the other
	// control characters.
	ansiEscape = regexp.MustCompile(`\x1b\[[0-?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)?|\x1b[@-Z\\-_]`)
	// An opening, closing or self-closing tag. Whether it is removed
	// depends on its name (wrapperName).
	anyTag = regexp.MustCompile(`<\s*/?\s*([A-Za-z][A-Za-z0-9_:.-]*)[^<>]*>`)
)

// roleTags are single-word tag names that read as a conversation role
// or a harness wrapper. Ordinary HTML tags such as <div> or <canvas> are
// left alone, since a record about web work names them.
var roleTags = map[string]bool{
	"system": true, "user": true, "assistant": true, "human": true, "instructions": true,
	"instruction": true, "prompt": true, "context": true, "tool": true, "document": true,
}

// wrapperName reports whether a tag name looks like a Claude Code,
// system or COAL wrapper: it holds "-", "_", ":" or ".", as in
// <system-reminder>, <coal-record>, <function_calls> or <x:y>, or it is
// a role name such as <system>.
func wrapperName(name string) bool {
	return strings.ContainsAny(name, "-_:.") || roleTags[strings.ToLower(name)]
}

// CleanText removes from s what could pass for something other than
// plain text: ANSI escape sequences, control characters (newlines and
// tabs become spaces), Unicode bidi and zero-width format characters,
// and tags that look like conversation wrappers (#52).
func CleanText(s string) string {
	s = ansiEscape.ReplaceAllString(s, "")
	s = strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t' || r == '\r':
			return ' '
		case unicode.IsControl(r), unicode.Is(unicode.Cf, r): // Cf holds the bidi and zero-width characters
			return -1
		}
		return r
	}, s)
	// Removing one tag can join the halves of another, as in
	// "<sys<x-y>tem>", so repeat until nothing changes.
	for {
		t := anyTag.ReplaceAllStringFunc(s, func(tag string) string {
			if wrapperName(anyTag.FindStringSubmatch(tag)[1]) {
				return ""
			}
			return tag
		})
		if t == s {
			return s
		}
		s = t
	}
}
