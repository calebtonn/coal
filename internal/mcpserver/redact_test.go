package mcpserver

import (
	"encoding/json"
	"strings"
	"testing"
)

func toJSON(v any) string { b, _ := json.Marshal(v); return string(b) }

// A key a model puts in coal_update_state or coal_record_intent never
// reaches the manifest, and coal_get and coal_find show the marker.
func TestSecretsAreRedactedThroughMCP(t *testing.T) {
	f := setup(t)
	key := "ghp_abcdefghijklmnopqrstuvwxyz0123456789"
	aws := "AKIAABCDEFGHIJKLMNOP"
	f.call("coal_update_state", map[string]any{"id": f.id, "nextStep": "rotate " + key, "summary": "uses " + aws + " budget"}, nil)
	var rec RecordOutput
	f.call("coal_record_intent", map[string]any{"summary": "make a travel budget with " + key, "summaryFromUser": true}, &rec)

	for name, args := range map[string]map[string]any{
		"coal_get":  {"id": f.id},
		"coal_find": {"query": "budget"},
	} {
		res := f.call(name, args, nil)
		text := resText(res)
		b, _ := res.StructuredContent.(map[string]any)
		all := text + strings.Repeat(" ", 1) + toJSON(b)
		if strings.Contains(all, key) || strings.Contains(all, aws) {
			t.Errorf("%s output holds a secret:\n%s", name, all)
		}
		if !strings.Contains(all, "[redacted: ") {
			t.Errorf("%s output has no marker:\n%s", name, all)
		}
	}
	if m, err := f.app.Get(rec.ID); err != nil || strings.Contains(m.Intent.Summary, key) || m.Intent.Source != "user" {
		t.Errorf("recorded intent: %+v %v", m, err)
	}
}
