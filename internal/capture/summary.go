package capture

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/calebtonn/coal/internal/secrets"
)

// MaxSummary is the longest intent summary taken from a prompt.
const MaxSummary = 200

var pastedBlock = regexp.MustCompile(`(?s)<pasted_content[^>]*>.*?</pasted_content[^>]*>`)

// stopPhrases are whole prompts that say "carry on" and nothing else.
var stopPhrases = map[string]bool{}

// fillerWords make up prompts like "yes please go ahead and continue".
var fillerWords = map[string]bool{}

func init() {
	for _, p := range []string{
		"continue", "yes", "go on", "ok", "okay", "next", "proceed", "keep going",
		"do it", "go ahead", "carry on", "sure", "yep", "yeah", "y", "go",
		"please continue", "continue please", "sounds good", "looks good", "lgtm",
		"thanks", "thank you", "resume", "start", "do that", "yes please",
	} {
		stopPhrases[p] = true
	}
	for _, w := range strings.Fields(`continue yes yep yeah ok okay go on ahead next
		proceed keep going do it that please sure carry and then now thanks thank you
		lgtm sounds good looks great fine alright right resume start just`) {
		fillerWords[w] = true
	}
}

// wrapperTags open text that Claude Code or another agent injected into
// the prompt stream, not words the user typed.
var wrapperTags = []string{
	"cross-session-message", "task-notification", "system-reminder",
	"local-command-stdout", "local-command-caveat", "command-name",
	"command-message", "command-args", "bash-input", "bash-stdout",
	"bash-stderr", "user-prompt-submit-hook",
}

// IsWrapper reports whether text, after leading space, opens with one of
// the known wrapper tags, such as <task-notification>. Other text that
// starts with "<", like "<div> is off centre", is the user's.
func IsWrapper(text string) bool {
	t := strings.TrimSpace(text)
	for _, tag := range wrapperTags {
		if rest, ok := strings.CutPrefix(t, "<"+tag); ok && (rest == "" || strings.ContainsRune("> /\t\n", rune(rest[0]))) {
			return true
		}
	}
	return false
}

// PickSummary applies the summary filter (#11) to a user prompt. After
// pasted blocks are removed it rejects slash commands, text opening
// with a known wrapper tag (IsWrapper), prompts under four words, stop-list replies
// and text that is mostly code or a stack trace. On accept it returns
// the first plain line, whitespace collapsed, cut to its first sentence when
// that is at most 200 characters, else to 200 characters on a word
// boundary (#28).
func PickSummary(prompt string) (string, bool) {
	// Redact first, so the summary cut never leaves a fragment of a key.
	text := strings.TrimSpace(pastedBlock.ReplaceAllString(secrets.Redact(prompt), ""))
	if text == "" || strings.HasPrefix(text, "/") || IsWrapper(text) {
		return "", false
	}
	if isStopPhrase(text) {
		return "", false
	}
	var plain []string
	code, lines := 0, 0
	for _, l := range strings.Split(text, "\n") {
		if strings.TrimSpace(l) == "" {
			continue
		}
		lines++
		if looksLikeCode(l) {
			code++
			continue
		}
		plain = append(plain, strings.Join(strings.Fields(l), " "))
	}
	if lines == 0 || code*10 > lines*4 {
		return "", false
	}
	if len(strings.Fields(strings.Join(plain, " "))) < 4 {
		return "", false
	}
	pick := strings.Join(plain, " ")
	for _, l := range plain {
		if len(strings.Fields(l)) >= 4 {
			pick = l
			break
		}
	}
	if sent, ok := firstSentence(pick, MaxSummary); ok {
		return sent, true
	}
	return trimWords(pick, MaxSummary), true
}

// markerRe matches a redaction marker, secrets.Marker(rule).
var markerRe = regexp.MustCompile(`\[redacted: [^\]\n]*\]`)

// firstSentence returns s up to and including its first sentence end when
// that is at most n runes. A sentence end is ".", "?" or "!" followed by a
// space or the end of s, outside any redaction marker. The first end is
// also the earliest, so if it is past n no end falls within n and ok is
// false (the caller then cuts on a word boundary).
func firstSentence(s string, n int) (string, bool) {
	marks := markerRe.FindAllStringIndex(s, -1)
	inMarker := func(i int) bool {
		for _, m := range marks {
			if m[0] <= i && i < m[1] {
				return true
			}
		}
		return false
	}
	for i := 0; i < len(s); i++ {
		if (s[i] != '.' && s[i] != '?' && s[i] != '!') || (i+1 < len(s) && s[i+1] != ' ') || inMarker(i) {
			continue
		}
		if utf8.RuneCountInString(s[:i+1]) > n {
			return "", false
		}
		return s[:i+1], true
	}
	return "", false
}

// IsRealPrompt reports whether prompt is words the user typed: not empty,
// not a slash command and not injected wrapper text (#21).
func IsRealPrompt(prompt string) bool {
	text := strings.TrimSpace(pastedBlock.ReplaceAllString(prompt, ""))
	return text != "" && !strings.HasPrefix(text, "/") && !IsWrapper(text)
}

// IsContinuation reports whether prompt is a reply that says "carry on"
// and nothing else, such as "continue" or "yes please go ahead". A new
// request, a slash command and injected text are not (#21).
func IsContinuation(prompt string) bool {
	text := strings.TrimSpace(pastedBlock.ReplaceAllString(prompt, ""))
	if !IsRealPrompt(prompt) {
		return false
	}
	// A prompt with no letter or digit ("???", "👍") says nothing.
	hasWord := strings.IndexFunc(text, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) >= 0
	return hasWord && isStopPhrase(text)
}

// isStopPhrase reports whether text, ignoring case and punctuation, is
// on the stop list or made only of filler words.
func isStopPhrase(text string) bool {
	norm := strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsSpace(r) {
			return unicode.ToLower(r)
		}
		return ' '
	}, text)
	words := strings.Fields(norm)
	if stopPhrases[strings.Join(words, " ")] {
		return true
	}
	for _, w := range words {
		if !fillerWords[w] {
			return false
		}
	}
	return true
}

var (
	stackFrame = regexp.MustCompile(`^at \S+.*[(:]`)
	errorHead  = regexp.MustCompile(`^[A-Za-z_.]*(Error|Exception|Panic)\b.*:`)
)

// looksLikeCode reports whether one line reads as code, a log line or a
// stack frame rather than prose.
func looksLikeCode(line string) bool {
	t := strings.TrimSpace(line)
	if t == "" {
		return false
	}
	first := []rune(t)[0]
	indented := len(t) < len(line) && unicode.IsSpace([]rune(line)[0])
	if indented && !unicode.IsLetter(first) && !unicode.IsDigit(first) && !strings.ContainsRune("-*+>•\"'", first) {
		return true
	}
	if stackFrame.MatchString(t) || errorHead.MatchString(t) ||
		strings.Contains(t, "Traceback") || strings.HasPrefix(t, `File "`) ||
		strings.HasPrefix(t, "goroutine ") || strings.HasPrefix(t, "```") {
		return true
	}
	last := t[len(t)-1]
	if last == '{' || last == '}' || last == ';' || first == '}' {
		return true
	}
	sym := 0
	for _, r := range t {
		if strings.ContainsRune("{}[]();=<>$#|&", r) {
			sym++
		}
	}
	return sym >= 3 && sym*5 > len([]rune(t))
}
