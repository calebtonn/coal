package store

import (
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/calebtonn/coal/internal/manifest"
	"github.com/calebtonn/coal/internal/secrets"
)

// maxSummary is the schema's maxLength for intent.summary.
const maxSummary = 200

// RedactManifest replaces credentials in every free-text field of m with
// "[redacted: <rule>]" and reports whether anything changed. The fields
// are the ones a person or a model writes prose into: intent.summary,
// intent.goal, intent.tags, state.summary, state.nextStep,
// state.openQuestions, context labels and artifact titles. Identifiers
// (ids, hashes, paths, timestamps, enums, provenance) are never touched,
// except that the userinfo of a URI in artifacts[].uri or a context key
// is stripped (StripURIUserinfo). The store calls it on every write and every read, so a
// manifest written before the redactor existed never reaches the index,
// the CLI, the MCP server or a resume line with its secret.
func RedactManifest(m *manifest.Manifest) bool { return len(RedactManifestRules(m)) > 0 }

// RedactManifestRules is RedactManifest, and returns the names of the rules
// that fired, sorted, once each; nil when nothing changed. It never logs,
// so reads can call it. The matched text is not returned.
func RedactManifestRules(m *manifest.Manifest) []string {
	firedSet := map[string]bool{}
	// text redacts one field in place and reports whether it changed.
	text := func(s *string) bool {
		r, fired := secrets.RedactText(*s)
		if len(fired) == 0 {
			return false
		}
		for _, n := range fired {
			firedSet[n] = true
		}
		*s = r
		return true
	}
	changed := text(&m.Intent.Summary)
	if changed && len([]rune(m.Intent.Summary)) > maxSummary {
		// A marker can be longer than the text it replaced.
		m.Intent.Summary = secrets.Cut(m.Intent.Summary, maxSummary)
	}
	for _, s := range []*string{&m.Intent.Goal, &m.State.NextStep, &m.State.Summary} {
		changed = text(s) || changed
	}
	for i := range m.State.OpenQuestions {
		changed = text(&m.State.OpenQuestions[i]) || changed
	}
	// uri strips the credentials from a URI, so a URL with user:token@
	// is stored without them.
	uri := func(s *string) bool {
		if r := StripURIUserinfo(*s); r != *s {
			firedSet["URI credentials"] = true
			*s = r
			return true
		}
		return false
	}
	for i := range m.Contexts {
		changed = text(&m.Contexts[i].Label) || changed
		changed = uri(&m.Contexts[i].Key) || changed
	}
	for i := range m.Artifacts {
		changed = text(&m.Artifacts[i].Title) || changed
		changed = uri(&m.Artifacts[i].URI) || changed
	}
	tags := false
	for i := range m.Intent.Tags {
		tags = text(&m.Intent.Tags[i]) || tags
	}
	if tags {
		// The schema wants unique tags, and two redacted tags can collide.
		seen := map[string]bool{}
		out := m.Intent.Tags[:0]
		for _, t := range m.Intent.Tags {
			if !seen[t] {
				seen[t] = true
				out = append(out, t)
			}
		}
		m.Intent.Tags = out
	}
	if len(firedSet) == 0 {
		return nil
	}
	names := make([]string, 0, len(firedSet))
	for n := range firedSet {
		names = append(names, n)
	}
	slices.Sort(names)
	return names
}

// uriUserinfo matches the scheme and userinfo of a URI such as
// https://user:pass@host/.
var uriUserinfo = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9+.-]*://)([^/?#@\s]+)@`)

// StripURIUserinfo removes credentials from the userinfo of a URI and
// leaves the rest: user:pass@host becomes host. A userinfo with a password
// is removed whole; a bare user name is kept unless it is itself a
// credential (https://ghp_...@github.com). A string that is not a URI with
// userinfo comes back unchanged. The artifact uri is part of the artifact's
// identity (ADR-019), so CanonicalURI applies this too, and a credential
// never makes two artifacts differ.
func StripURIUserinfo(raw string) string {
	m := uriUserinfo.FindStringSubmatch(raw)
	if m == nil {
		return raw
	}
	if strings.Contains(m[2], ":") || secrets.Redact(m[2]) != m[2] {
		return m[1] + raw[len(m[0]):]
	}
	return raw
}

// redactStrings redacts every string reachable from v in place: struct
// fields, slice elements and map values. v must be a pointer for the
// change to reach the caller; anything else is left alone.
func redactStrings(v reflect.Value) {
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if !v.IsNil() {
			redactStrings(v.Elem())
		}
	case reflect.Struct:
		for i := range v.NumField() {
			if v.Type().Field(i).IsExported() {
				redactStrings(v.Field(i))
			}
		}
	case reflect.Slice, reflect.Array:
		for i := range v.Len() {
			redactStrings(v.Index(i))
		}
	case reflect.Map:
		for _, k := range v.MapKeys() {
			if e := v.MapIndex(k); e.Kind() == reflect.String {
				v.SetMapIndex(k, reflect.ValueOf(secrets.Redact(e.String())).Convert(e.Type()))
			}
		}
	case reflect.String:
		if v.CanSet() {
			v.SetString(secrets.Redact(v.String()))
		}
	}
}
