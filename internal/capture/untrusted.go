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
	// An opening, closing or self-closing tag; its name decides whether
	// it is a wrapper that is removed outright.
	anyTag = regexp.MustCompile(`<\s*/?\s*([^\s<>/]+)[^<>]*>`)
)

// removedTags are tag names that read as a conversation role, a harness
// wrapper or COAL's own record block. Such tags are removed with their
// brackets; any other tag only has its brackets replaced (see CleanText).
var removedTags = map[string]bool{
	"coal-record": true, "system": true, "user": true, "assistant": true, "human": true,
	"instructions": true, "instruction": true, "function_calls": true, "function_results": true,
	"invoke": true, "parameter": true, "tool_use": true, "tool_result": true,
}

func init() {
	for _, t := range wrapperTags {
		removedTags[t] = true
	}
}

// CleanText makes record text safe to show a model or a terminal (#52):
//   - ANSI escape sequences and control characters are removed, and every
//     kind of whitespace becomes a plain space;
//   - Unicode format characters (bidi overrides, zero-width spaces) are
//     removed, except the zero-width joiner that emoji are built with;
//   - tags named in removedTags, such as <system-reminder> or
//     </coal-record>, are removed;
//   - every other "<" and ">" becomes "‹" and "›", so no text can form a
//     tag, whatever its spelling, case, lookalike letters or split across
//     fields. The words are kept: "<div>" reads as "‹div›".
func CleanText(s string) string {
	s = ansiEscape.ReplaceAllString(s, "")
	s = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r):
			return ' '
		case r == '\u200d':
			return r
		case unicode.IsControl(r), unicode.Is(unicode.Cf, r):
			return -1
		}
		return r
	}, s)
	// Removing one tag can join the halves of another, as in
	// "<sys<x>tem-reminder>", so repeat until nothing changes.
	for {
		t := anyTag.ReplaceAllStringFunc(s, func(tag string) string {
			if removedTags[strings.ToLower(anyTag.FindStringSubmatch(tag)[1])] {
				return ""
			}
			return tag
		})
		if t == s {
			break
		}
		s = t
	}
	return strings.NewReplacer("<", "‹", ">", "›").Replace(s)
}
