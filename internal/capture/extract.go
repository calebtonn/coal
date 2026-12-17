package capture

import (
	"regexp"
	"strings"

	"github.com/calebtonn/coal/internal/secrets"
)

// MaxStateSummary is the longest state summary taken from a message.
const MaxStateSummary = 300

var (
	leadMarkers = regexp.MustCompile(`^(?:[-*+]\s+|\d+[.)]\s+)?(?:\*\*|__)?`)
	nextLabel   = regexp.MustCompile(`(?i)^next(?:\s+steps?)?\s*(?:\*\*|__)?\s*:\s*(?:\*\*|__)?\s*`)
	// nextSaid matches "(The) next step(s) is/are/would be/will be ...".
	nextSaid = regexp.MustCompile(`(?i)^(?:the\s+)?next\s+steps?\s+(?:is|are|would\s+be|will\s+be)\b\s*:?\s*(?:\*\*|__)?\s*`)
	// vagueStep matches a whole step that says nothing, such as "unclear".
	vagueStep = regexp.MustCompile(`(?i)^(?:(?:still|yet)\s+)?(?:unclear|unknown|not\s+(?:yet\s+)?(?:clear|known|decided|sure)|tbd|undecided|open|to\s+be\s+(?:decided|determined))(?:\s+(?:yet|for\s+now))?$`)
)

// ExtractState is the sessionEnd fallback (#2) for when the model did not
// record state itself. summary is the first paragraph of the last
// assistant message, cut to 300 characters on a word boundary. nextStep
// comes only from the last line that starts with "Next step", "Next
// steps" or "Next:", or a sentence such as "The next step is ...",
// optionally after a bullet or bold marker; when the label ends the line,
// the first item on the following line is used. A vague step ("unclear",
// "TBD") in the sentence form gives no next step.
func ExtractState(lastAssistantMessage string) (summary, nextStep string) {
	// Redact before trimming, so a cut cannot leave half a key. The input
	// may be a transcript line that never passed through capture.
	msg := strings.ReplaceAll(secrets.Redact(lastAssistantMessage), "\r\n", "\n")
	for _, para := range strings.Split(msg, "\n\n") {
		if p := strings.Join(strings.Fields(para), " "); p != "" {
			summary = trimWords(p, MaxStateSummary)
			break
		}
	}
	lines := strings.Split(msg, "\n")
	for i, l := range lines {
		t := leadMarkers.ReplaceAllString(strings.TrimSpace(l), "")
		loc := nextLabel.FindStringIndex(t)
		said := false
		if loc == nil {
			if loc = nextSaid.FindStringIndex(t); loc == nil {
				continue
			}
			said = true
		}
		step := t[loc[1]:]
		if strings.TrimSpace(step) == "" {
			for _, n := range lines[i+1:] {
				if n = strings.TrimSpace(n); n != "" {
					step = leadMarkers.ReplaceAllString(n, "")
					break
				}
			}
		}
		step = cleanStep(step)
		if said && vagueStep.MatchString(step) {
			continue
		}
		if step != "" {
			nextStep = step
		}
	}
	return summary, nextStep
}

func cleanStep(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	s = strings.TrimSuffix(strings.TrimSuffix(s, "**"), "__")
	s = strings.TrimSuffix(strings.TrimSpace(s), ".")
	return trimWords(s, MaxStateSummary)
}
