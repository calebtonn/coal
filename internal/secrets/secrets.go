// Package secrets holds the one list of credential patterns COAL uses.
// The store scans artifact bodies with it (Scan) and every point where
// free text enters COAL redacts with it (RedactText), so the two cannot
// drift apart. The rule name is recorded or shown; the matched text never
// is.
package secrets

import (
	"bytes"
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
	// find, when set, replaces re: it returns the byte ranges to redact.
	find func(b []byte) [][2]int
}

// Rules is the ordered rule list. The first rule that matches a body
// names the skip, so specific rules come before generic ones.
var Rules = []Rule{
	{Name: "sk- key", re: skCandidate, accept: func(b []byte, m []int) bool { return isSKKey(b, m) }},
	{Name: "Stripe key", re: regexp.MustCompile(`\b[sr]k_(live|test)_[A-Za-z0-9]{16,}|\bpk_live_[A-Za-z0-9]{16,}`)},
	{Name: "Slack token", re: regexp.MustCompile(`\bxox[abprse]-[A-Za-z0-9-]{10,}|\bxapp-[A-Za-z0-9-]{10,}`)},
	{Name: "GitHub token", re: regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{20,}|\bgithub_pat_[A-Za-z0-9_]{22,}`)},
	{Name: "GitLab token", re: regexp.MustCompile(`\bglpat-[A-Za-z0-9_-]{20,}`)},
	{Name: "npm token", re: regexp.MustCompile(`\bnpm_[A-Za-z0-9]{36,}`)},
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
	// A netrc line starts with "machine <host>" or "default" and carries
	// the netrc tokens on the same line, so prose that only mentions a
	// login and a password is left alone. A file named .netrc or _netrc is
	// refused by name. Only the password is redacted in text.
	{Name: "netrc password", re: netrcRe, group: 1},
	// The key itself runs from the header to the footer. With no footer,
	// such as a prompt cut short, it runs to the next blank line, the end
	// of a diff hunk or file header, a closing double quote, or the end of
	// the text, so one cut key does not hide what follows it.
	{Name: "private key", find: privateKeySpans},
	{Name: "Bearer token", NotInTests: true, group: 1,
		re:     regexp.MustCompile(`(?i)\bauthorization["']?\s*[:=]\s*["']?bearer\s+([A-Za-z0-9._~+/=-]{16,})`),
		accept: func(b []byte, m []int) bool { return !placeholder(string(b[m[2]:m[3]])) }},
	{Name: "URL credentials", group: 1,
		re: regexp.MustCompile(`\b[A-Za-z][A-Za-z0-9+.-]*://([^\s/:@"'<>\[\]]+:[^\s/?#"'<>\[\]]+)@`),
		accept: func(b []byte, m []int) bool {
			_, pass, _ := strings.Cut(string(b[m[2]:m[3]]), ":")
			return !placeholder(pass)
		}},
	// The AWS secret access key is 40 base64 characters (30 to 64 are
	// taken, so a mistyped one is covered) with no prefix of its own, so it
	// counts only after its name, quoted or not. The match takes the whole
	// run of base64 characters; a run longer than 64 is not a key and is
	// left whole, never cut part way.
	{Name: "AWS secret key", group: 1,
		re: regexp.MustCompile(`(?i)\baws[_-]secret[_-]access[_-]key["']?\s*[:=]\s*["']?([A-Za-z0-9/+]{30,}={0,2})`),
		accept: func(b []byte, m []int) bool {
			v := string(b[m[2]:m[3]])
			return len(strings.TrimRight(v, "=")) <= 64 && !placeholder(v)
		}},
	// An unquoted NAME=value, as in a .env file or a command line. The name
	// must be all upper case or all lower case, split on _ or -, with a
	// secret word as one of its parts. With no space around the = the value
	// is taken as it is. With a space around = or :, the value must contain
	// a digit, so code such as password = form.value is not matched; a
	// spaced value with no digit is a documented limit. A bare name:value
	// with no space is not matched. The quoted form is the generic rule.
	{Name: "env assignment", NotInTests: true, find: envSpans},
	{Name: "generic secret", NotInTests: true, group: 1,
		// The key name ends at the keyword, or at the keyword followed
		// by _key, -key, _value or -value, so tokenizer: "bert-base" and
		// secret_sauce = "..." are not credentials. Other identifier
		// parts may come before it (client_secret, db_password).
		re: regexp.MustCompile(`(?i)(?:api[_-]?key|secret|token|passwd|password)(?:[_-](?:key|value))?["']?\s*[:=]\s*["']([^"']{8,})["']`),
		// A value that starts AIza belongs to the Google API key rule,
		// which leaves low-entropy samples alone, such as the key in a
		// Firebase config page.
		accept: func(b []byte, m []int) bool {
			v := string(b[m[2]:m[3]])
			return !strings.HasPrefix(v, "AIza") && !placeholder(v)
		}},
}

var (
	netrcTokens = `(?:[ \t]+(?:login|account|port|macdef)[ \t]+\S+)`
	netrcRe     = regexp.MustCompile(`(?m)^[ \t]*(?:machine[ \t]+\S+` + netrcTokens + `*|default` + netrcTokens + `+)[ \t]+password[ \t]+(\S+)`)

	pemHeader = regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY(?: BLOCK)?-----`)
	pemFooter = regexp.MustCompile(`-----END [A-Z ]*PRIVATE KEY(?: BLOCK)?-----`)
	// pemStop ends a key that has no footer. The newline is not part of
	// the key.
	armorBlank = regexp.MustCompile(`\r?\n[ \t]*\r?\n`)
	pemStop    = regexp.MustCompile(`\r?\n[ \t]*\r?\n|\r?\n(?:@@|diff --git |\+\+\+ |--- |commit [0-9a-f]{7,})|"`)
)

var envRe = regexp.MustCompile(`\b([A-Za-z0-9_-]+)([ \t]*[=:][ \t]*)([^\s"'` + "`" + `#=,;)][^\s"'` + "`" + `#,;)]{7,})`)

// envSpans returns the values of secret-named assignments in b. After a
// match that does not count, the search resumes at its value, so
// "not json: DB_PASSWORD=x" still finds DB_PASSWORD.
func envSpans(b []byte) [][2]int {
	var out [][2]int
	pos := 0
	for pos < len(b) {
		m := envRe.FindSubmatchIndex(b[pos:])
		if m == nil {
			break
		}
		for i := range m {
			if m[i] >= 0 {
				m[i] += pos
			}
		}
		sep, v := string(b[m[4]:m[5]]), string(b[m[6]:m[7]])
		ok := sep == "=" || sep != ":" && strings.ContainsAny(v, "0123456789")
		if ok && secretName(string(b[m[2]:m[3]])) && !placeholder(v) && !callRe.MatchString(v) {
			out = append(out, [2]int{m[6], m[7]})
			pos = m[7]
		} else {
			pos = m[6]
		}
	}
	return out
}

// privateKeySpans returns the PEM private keys in b.
func privateKeySpans(b []byte) [][2]int {
	var out [][2]int
	pos := 0
	for pos < len(b) {
		h := pemHeader.FindIndex(b[pos:])
		if h == nil {
			break
		}
		start, rest := pos+h[0], pos+h[1]
		// A key ends at its footer, looked for before the next header.
		// Only a key with no footer uses the stop conditions.
		limit := len(b)
		if nh := pemHeader.FindIndex(b[rest:]); nh != nil {
			limit = rest + nh[0]
		}
		end := limit
		if f := pemFooter.FindIndex(b[rest:limit]); f != nil {
			end = rest + f[1]
		} else {
			// PGP armor has a blank line between its headers and the key
			// body, so the blank-line stop starts after it.
			from := rest
			if bytes.HasSuffix(b[start:rest], []byte(" BLOCK-----")) {
				if i := armorBlank.FindIndex(b[rest:limit]); i != nil {
					from = rest + i[1]
				}
			}
			if st := pemStop.FindIndex(b[from:limit]); st != nil {
				end = from + st[0]
			}
		}
		out = append(out, [2]int{start, end})
		pos = end
	}
	return out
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

// placeholderEquals are whole values that are never a credential. The
// value must equal one of them; a value that merely contains one is real.
var placeholderEquals = []string{
	"changeme", "example", "password", "passwd", "secret", "token", "test", "testing", "user", "pass",
	"null", "undefined", "none", "empty", "todo", "fixme", "sample", "string",
}

var placeholderRuns = regexp.MustCompile(`^(?:[xX]{3,}|\*{3,})$`)

// placeholder reports whether v is a template or an example rather than a
// credential. The list is explicit: <...>, ${...}, {{...}}, a whole value
// from placeholderEquals, a run of x or *, or text with whitespace, which
// is prose (a passphrase with spaces is never redacted by the generic
// rules; that is a documented limit). Surrounding quotes and brackets are
// ignored. Anything else counts as real.
func placeholder(v string) bool {
	if strings.ContainsAny(v, " \t\r\n") {
		return true
	}
	t := strings.Trim(v, "\"'`()[]")
	switch {
	case strings.HasPrefix(t, "<") && strings.HasSuffix(t, ">"),
		strings.HasPrefix(t, "${") && strings.HasSuffix(t, "}"),
		strings.HasPrefix(t, "{{") && strings.HasSuffix(t, "}}"):
		return true
	}
	return placeholderRuns.MatchString(t) || slices.Contains(placeholderEquals, strings.ToLower(t))
}

// secretName reports whether an assignment name is env style (all upper
// case or all lower case, digits, _ and -) and has a secret word as one of
// its parts: password, passwd, secret, token, apikey, api_key, access_key,
// private_key.
func secretName(n string) bool {
	if n != strings.ToUpper(n) && n != strings.ToLower(n) {
		return false
	}
	parts := strings.FieldsFunc(strings.ToLower(n), func(r rune) bool { return r == '_' || r == '-' })
	for i, p := range parts {
		switch p {
		case "password", "passwd", "secret", "token", "apikey":
			return true
		case "key":
			if i > 0 && (parts[i-1] == "api" || parts[i-1] == "access" || parts[i-1] == "private") {
				return true
			}
		}
	}
	return false
}

// callRe matches a value that is code, such as getPassword(user).
var callRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.]*\(`)

// spans returns the byte ranges rule r redacts in b.
func (r *Rule) spans(b []byte, first bool) [][2]int {
	var out [][2]int
	if r.find != nil {
		out = r.find(b)
		if first && len(out) > 1 {
			out = out[:1]
		}
		return out
	}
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
		sp := keepOutsideMarkers(s, r.spans([]byte(s), false))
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

// keepOutsideMarkers drops the spans that cut into an existing redaction
// marker: one that starts or ends inside it, or sits wholly inside it. A
// span that swallows a whole marker stays, because the bigger marker
// replaces it. No rule can then match its own marker, and a marker is
// never inserted inside another, so RedactText is idempotent.
func keepOutsideMarkers(s string, sp [][2]int) [][2]int {
	if len(sp) == 0 || !strings.Contains(s, "[redacted: ") {
		return sp
	}
	marks := markerRe.FindAllStringIndex(s, -1)
	var out [][2]int
next:
	for _, x := range sp {
		for _, m := range marks {
			if x[0] < m[1] && m[0] < x[1] && (x[0] > m[0] || m[1] > x[1]) {
				continue next
			}
		}
		out = append(out, x)
	}
	return out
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
