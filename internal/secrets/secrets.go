// Package secrets holds the one list of credential patterns COAL uses.
// The store scans artifact bodies with it (Scan) and every point where
// free text enters COAL redacts with it (RedactText), so the two cannot
// drift apart. The rule name is recorded or shown; the matched text never
// is.
package secrets

import (
	"regexp"
	"slices"
	"strings"
)

// Rule is one credential pattern.
type Rule struct {
	// Name is recorded in a skipped note and shown in the redaction marker.
	Name string
	// NotInTests exempts test and fixture file bodies, which often carry
	// sample tokens on purpose. Text is never exempt.
	NotInTests bool

	re *regexp.Regexp
	// group is the submatch to redact; 0 is the whole match.
	group int
	// accept, when set, decides whether a match counts. m holds the
	// submatch indexes from FindAllSubmatchIndex.
	accept func(b []byte, m []int) bool
}

// Rules is the ordered rule list. The first rule that matches a body
// names the skip, so specific rules come before generic ones.
var Rules = []Rule{
	{Name: "sk- key", re: skCandidate, accept: func(b []byte, m []int) bool { return isSKKey(b, m) }},
	{Name: "Stripe key", re: regexp.MustCompile(`\b[sr]k_(live|test)_[A-Za-z0-9]{16,}|\bpk_live_[A-Za-z0-9]{16,}`)},
	{Name: "Slack token", re: regexp.MustCompile(`\b(xox[abps]-|xapp-[A-Za-z0-9-]{10,})`)},
	{Name: "GitHub token", re: regexp.MustCompile(`\b(gh[pousr]_[A-Za-z0-9]{20,}|github_pat_)`)},
	{Name: "GitLab token", re: regexp.MustCompile(`\bglpat-[A-Za-z0-9_-]{20,}`)},
	{Name: "npm token", re: regexp.MustCompile(`\bnpm_[A-Za-z0-9]{36}`)},
	{Name: "PyPI token", re: regexp.MustCompile(`\bpypi-[A-Za-z0-9_-]{50,}`)},
	{Name: "AWS access key", re: regexp.MustCompile(`\bAKIA[0-9A-Z]{16}`)},
	{Name: "AWS temporary key", re: regexp.MustCompile(`\bASIA[0-9A-Z]{16}`)},
	// A Google API key is AIza and 35 more characters. A run of one or two
	// characters is a placeholder, not a key.
	{Name: "Google API key", re: regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{35}`), accept: func(b []byte, m []int) bool {
		return distinct(b[m[0]+4:m[1]]) >= 8
	}},
	{Name: "SendGrid key", re: regexp.MustCompile(`\bSG\.[A-Za-z0-9_-]{16,}\.[A-Za-z0-9_-]{16,}`)},
	// Twilio account and API key SIDs: AC or SK and 32 hex digits.
	{Name: "Twilio key", re: regexp.MustCompile(`\b(AC|SK)[0-9a-fA-F]{32}\b`), accept: func(b []byte, m []int) bool {
		return distinct(b[m[0]+2:m[1]]) >= 6
	}},
	{Name: "Azure storage key", re: regexp.MustCompile(`(?i)\bAccountKey\s*=\s*([A-Za-z0-9+/]{20,}={0,2})`), group: 1},
	{Name: "JWT", NotInTests: true, re: regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{40,}`)},
	// A netrc line names a machine or login next to the password; a file
	// named .netrc or _netrc is refused by name. Only the password is
	// redacted in text.
	{Name: "netrc password", re: regexp.MustCompile(`(?m)^.*\b(machine|login)\s+\S+.*\bpassword\s+(\S+)`), group: 2},
	// The key itself runs from the header to the footer, or to the end of
	// the text when there is no footer, such as a prompt cut short.
	{Name: "private key", re: regexp.MustCompile(`(?s)-----BEGIN [A-Z ]*PRIVATE KEY-----.*?(?:-----END [A-Z ]*PRIVATE KEY-----|\z)`)},
	{Name: "Bearer token", NotInTests: true, group: 1,
		re:     regexp.MustCompile(`(?i)\bauthorization["']?\s*[:=]\s*["']?bearer\s+([A-Za-z0-9._~+/=-]{16,})`),
		accept: func(b []byte, m []int) bool { return !placeholder(string(b[m[2]:m[3]])) }},
	{Name: "URL credentials", group: 1,
		re: regexp.MustCompile(`\b[A-Za-z][A-Za-z0-9+.-]*://([^\s/:@"'<>\[\]]+:[^\s/@"'<>\[\]]+)@`),
		accept: func(b []byte, m []int) bool {
			_, pass, _ := strings.Cut(string(b[m[2]:m[3]]), ":")
			return !placeholder(pass)
		}},
	{Name: "generic secret", NotInTests: true, group: 1,
		re: regexp.MustCompile(`(?i)(?:api[_-]?key|secret|token|passwd|password)[\w-]*["']?\s*[:=]\s*["']([^"']{8,})["']`),
		// A value that starts AIza belongs to the Google API key rule,
		// which leaves low-entropy samples alone, such as the key in a
		// Firebase config page.
		accept: func(b []byte, m []int) bool {
			v := string(b[m[2]:m[3]])
			return !strings.HasPrefix(v, "AIza") && !placeholder(v)
		}},
}

// skCandidate finds sk- runs; isSKKey decides which are keys. A key is
// either a known prefix (sk-proj-, sk-ant-, sk-live-, sk-test-, sk-or-,
// sk-svcacct-) followed by 20 or more token characters, or a run of 20 or
// more with a digit and both cases. The character before "sk-" must not
// be a letter, digit, '-', '_' or '.', so CSS classes like .sk-circle and
// ids like task-sk-2025 do not count. Stripe's underscore form is the
// "Stripe key" rule.
var (
	skCandidate = regexp.MustCompile(`sk-[A-Za-z0-9_-]{20,}`)
	skKnown     = regexp.MustCompile(`^sk-(proj|ant|live|test|or|svcacct)-[A-Za-z0-9_-]{20,}`)
)

func isSKKey(body []byte, loc []int) bool {
	if i := loc[0]; i > 0 {
		c := body[i-1]
		if c == '-' || c == '_' || c == '.' || c >= '0' && c <= '9' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' {
			return false
		}
	}
	run := body[loc[0]:loc[1]]
	if skKnown.Match(run) {
		return true
	}
	var digit, upper, lower bool
	for _, c := range run[3:] {
		digit = digit || c >= '0' && c <= '9'
		upper = upper || c >= 'A' && c <= 'Z'
		lower = lower || c >= 'a' && c <= 'z'
	}
	return digit && upper && lower
}

// distinct counts the distinct bytes in b.
func distinct(b []byte) int {
	var seen [256]bool
	n := 0
	for _, c := range b {
		if !seen[c] {
			seen[c] = true
			n++
		}
	}
	return n
}

// placeholderContains are fragments that make a value an example.
var placeholderContains = []string{
	"changeme", "change-me", "change_me", "your", "example", "placeholder", "redacted", "dummy",
	"replace", "insert", "xxxx", "****", "....",
}

// placeholderEquals are whole values that are never a credential.
var placeholderEquals = []string{
	"password", "passwd", "secret", "token", "test", "testing", "user", "pass", "null", "undefined",
	"none", "empty", "todo", "fixme", "sample", "string", "secret-here", "token-here", "password-here",
}

// placeholder reports whether v looks like a template, an environment
// reference or an example value rather than a real credential: a
// variable reference (${X}, $X, {{x}}, <x>, %x%), a known placeholder
// word, whitespace (prose, not a credential), or fewer than four
// distinct characters ("xxxxxxxx").
func placeholder(v string) bool {
	if strings.ContainsAny(v, " \t\r\n") || distinct([]byte(v)) < 4 {
		return true
	}
	if strings.ContainsAny(v[:1], "$<{%@") || strings.Contains(v, "${") || strings.Contains(v, "{{") ||
		strings.Contains(v, "<") || strings.HasSuffix(v, "%") || strings.HasPrefix(v, "process.env") || strings.HasPrefix(v, "os.environ") {
		return true
	}
	l := strings.ToLower(v)
	for _, w := range placeholderContains {
		if strings.Contains(l, w) {
			return true
		}
	}
	return slices.Contains(placeholderEquals, l)
}

// spans returns the byte ranges rule r redacts in b.
func (r *Rule) spans(b []byte, first bool) [][2]int {
	var out [][2]int
	for _, m := range r.re.FindAllSubmatchIndex(b, -1) {
		if r.accept != nil && !r.accept(b, m) {
			continue
		}
		s, e := m[2*r.group], m[2*r.group+1]
		if s < 0 {
			continue
		}
		out = append(out, [2]int{s, e})
		if first {
			break
		}
	}
	return out
}

// Scan returns the name of the first rule that matches body, or "". With
// inTests set, rules marked NotInTests are skipped.
func Scan(body []byte, inTests bool) string {
	for i := range Rules {
		r := &Rules[i]
		if r.NotInTests && inTests {
			continue
		}
		if len(r.spans(body, true)) > 0 {
			return r.Name
		}
	}
	return ""
}

// Marker is what a redacted span becomes.
func Marker(rule string) string { return "[redacted: " + rule + "]" }

var markerRe = regexp.MustCompile(`\[redacted: [^\]\n]*\]`)

// RedactText replaces every span a rule matches in s with
// "[redacted: <rule name>]" and returns the new text and the names of the
// rules that fired, in rule order, once each. Text with no match comes
// back byte-identical with a nil list. Rules run in order over the
// progressively redacted text, so a marker is never matched again and
// RedactText is idempotent. The matched text is not kept anywhere.
func RedactText(s string) (string, []string) {
	var fired []string
	for i := range Rules {
		r := &Rules[i]
		sp := r.spans([]byte(s), false)
		if len(sp) == 0 {
			continue
		}
		var b strings.Builder
		last := 0
		for _, x := range sp {
			if x[0] < last {
				continue
			}
			b.WriteString(s[last:x[0]])
			b.WriteString(Marker(r.Name))
			last = x[1]
		}
		b.WriteString(s[last:])
		s = b.String()
		fired = append(fired, r.Name)
	}
	return s, fired
}

// Redact is RedactText without the rule list.
func Redact(s string) string {
	out, _ := RedactText(s)
	return out
}

// inMarker returns the start of the redaction marker that a cut at byte
// offset i would split, or -1. Offsets are into s.
func inMarker(s string, i int) (start, end int) {
	if !strings.Contains(s, "[redacted: ") {
		return -1, -1
	}
	for _, m := range markerRe.FindAllStringIndex(s, -1) {
		if m[0] < i && i < m[1] {
			return m[0], m[1]
		}
	}
	return -1, -1
}

// Cut returns s cut to at most n runes. A cut that would fall inside a
// redaction marker moves back to before the marker, so a marker is whole
// or gone.
func Cut(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	cut := len(string(r[:n]))
	if st, _ := inMarker(s, cut); st >= 0 {
		cut = st
	}
	return s[:cut]
}

// CutWords returns s cut to at most n runes, on a word boundary when one
// exists in the kept part, trailing spaces dropped. Spaces inside a
// redaction marker are not boundaries.
func CutWords(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	cut := Cut(s, n)
	if next := r[n]; next != ' ' {
		for i := len(cut) - 1; i > 0; i-- {
			if cut[i] == ' ' {
				if st, _ := inMarker(s, i); st >= 0 {
					continue
				}
				cut = cut[:i]
				break
			}
		}
	}
	return strings.TrimRight(cut, " ")
}

// Tail returns the last n runes of s, starting after any redaction marker
// that the cut would split.
func Tail(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	start := len(string(r[:len(r)-n]))
	if _, en := inMarker(s, start); en >= 0 {
		start = en
	}
	return s[start:]
}
