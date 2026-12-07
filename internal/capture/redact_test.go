package capture

import (
	"encoding/json"
	"strings"
	"testing"
)

const (
	antKey = "sk-ant-api03-abcdefghijklmnopqrstuvwxyz0123"
	ghKey  = "ghp_abcdefghijklmnopqrstuvwxyz0123456789"
	awsKey = "AKIAABCDEFGHIJKLMNOP"
	pem    = "-----BEGIN RSA PRIVATE KEY-----\nMIIEowIBAAKCAQEAsecretpemmaterial\n-----END RSA PRIVATE KEY-----"
)

func payload(t *testing.T, kv map[string]any) []byte {
	t.Helper()
	kv["session_id"], kv["cwd"] = "s1", "/p"
	b, err := json.Marshal(kv)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestFromClaudeCodeRedactsPromptAndMessage(t *testing.T) {
	text := "Build a budget tracker with " + antKey + " and " + ghKey + " and " + awsKey + "\n" + pem + "\nthanks"
	e, err := FromClaudeCode("UserPromptSubmit", payload(t, map[string]any{"prompt": text}))
	if err != nil || e == nil {
		t.Fatal(e, err)
	}
	for _, s := range []string{antKey, ghKey, awsKey, "BEGIN RSA PRIVATE KEY", "secretpemmaterial"} {
		if strings.Contains(e.Prompt, s) {
			t.Errorf("prompt holds %q: %q", s, e.Prompt)
		}
	}
	for _, m := range []string{"[redacted: sk- key]", "[redacted: GitHub token]", "[redacted: AWS access key]", "[redacted: private key]"} {
		if !strings.Contains(e.Prompt, m) {
			t.Errorf("prompt lacks %s: %q", m, e.Prompt)
		}
	}
	e, err = FromClaudeCode("Stop", payload(t, map[string]any{"last_assistant_message": "Done. " + text}))
	if err != nil || e == nil {
		t.Fatal(e, err)
	}
	if strings.Contains(e.LastAssistantMessage, antKey) || strings.Contains(e.LastAssistantMessage, "secretpemmaterial") ||
		!strings.Contains(e.LastAssistantMessage, "[redacted: sk- key]") {
		t.Errorf("message: %q", e.LastAssistantMessage)
	}
}

func TestPromptWithoutSecretIsUnchanged(t *testing.T) {
	text := "Build me a household budget tracker as a single HTML page. Use a token bucket for rate limits."
	e, _ := FromClaudeCode("UserPromptSubmit", payload(t, map[string]any{"prompt": text}))
	if e.Prompt != text {
		t.Errorf("changed: %q", e.Prompt)
	}
}

// A key that the 8,000 character cap would cut in half must be redacted
// first, so no fragment is left.
func TestRedactionBeforeTheCap(t *testing.T) {
	text := strings.Repeat("a", MaxText-10) + " " + antKey + " tail"
	e, _ := FromClaudeCode("UserPromptSubmit", payload(t, map[string]any{"prompt": text}))
	if strings.Contains(e.Prompt, "sk-ant") || strings.Contains(e.Prompt, "api03") {
		t.Errorf("fragment survived: ...%q", e.Prompt[len(e.Prompt)-40:])
	}
	if n := len([]rune(e.Prompt)); n > MaxText {
		t.Errorf("%d runes", n)
	}
	// The same for the head and tail cut of a long message.
	msg := strings.Repeat("b", MaxText/2-5) + " " + antKey + strings.Repeat("c", 100) + strings.Repeat("d", MaxText)
	e, _ = FromClaudeCode("Stop", payload(t, map[string]any{"last_assistant_message": msg}))
	if strings.Contains(e.LastAssistantMessage, "sk-ant") || strings.Contains(e.LastAssistantMessage, "[redacted: sk-") &&
		!strings.Contains(e.LastAssistantMessage, "[redacted: sk- key]") {
		t.Errorf("message cut: %q", e.LastAssistantMessage[MaxText/2-20:MaxText/2+30])
	}
}

func TestSummaryAndStateCutsKeepMarkersWhole(t *testing.T) {
	prompt := strings.Repeat("word ", 38) + "key " + antKey + " end of the prompt text"
	sum, ok := PickSummary(prompt)
	if !ok || strings.Contains(sum, "sk-ant") || len([]rune(sum)) > MaxSummary {
		t.Fatalf("%q %v", sum, ok)
	}
	if strings.Contains(sum, "[redacted") && !strings.HasSuffix(sum, "[redacted: sk- key]") && !strings.Contains(sum, "[redacted: sk- key] ") {
		t.Errorf("marker cut: %q", sum)
	}
	state, next := ExtractState("Key is " + ghKey + " today.\n\nNext step: rotate " + awsKey)
	if strings.Contains(state, "ghp_") || strings.Contains(next, "AKIA") || !strings.Contains(next, "[redacted: AWS access key]") {
		t.Errorf("state %q next %q", state, next)
	}
}
