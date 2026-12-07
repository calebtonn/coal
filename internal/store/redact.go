package store

import (
	"reflect"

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
// (ids, hashes, uris, paths, timestamps, enums, provenance) are never
// touched. The store calls it on every write and every read, so a
// manifest written before the redactor existed never reaches the index,
// the CLI, the MCP server or a resume line with its secret.
func RedactManifest(m *manifest.Manifest) bool {
	// text redacts one field in place and reports whether it changed.
	text := func(s *string) bool {
		r, fired := secrets.RedactText(*s)
		if len(fired) == 0 {
			return false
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
	for i := range m.Contexts {
		changed = text(&m.Contexts[i].Label) || changed
	}
	for i := range m.Artifacts {
		changed = text(&m.Artifacts[i].Title) || changed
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
	return changed || tags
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
