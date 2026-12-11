package capture

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/calebtonn/coal/internal/secrets"
)

func TestPickSummarySentence(t *testing.T) {
	long := strings.Repeat("word ", 50) // 250 runes
	cases := []struct{ name, in, want string }{
		{"issue prompt",
			"Build me a household budget tracker as a single HTML page. Write it to budget.html in this directory. When you are done, call the coal_update_state tool with nextStep set to the most useful next step, then finish with one line that starts with 'Next step:'.",
			"Build me a household budget tracker as a single HTML page."},
		{"question", "Can you build me a budget tracker? I want it in one file.", "Can you build me a budget tracker?"},
		{"exclamation", "Build me a budget tracker now! Make it pretty.", "Build me a budget tracker now!"},
		{"short, no end", "Build me a budget tracker", "Build me a budget tracker"},
		{"ends at string end", "Build me a budget tracker.", "Build me a budget tracker."},
		{"dot inside word is not an end", "Edit budget.html so it has a total row. Then stop.", "Edit budget.html so it has a total row."},
	}
	for _, c := range cases {
		if got, ok := PickSummary(c.in); !ok || got != c.want {
			t.Errorf("%s: got %q, %v; want %q", c.name, got, ok, c.want)
		}
	}

	// A first sentence over 200 runes, with its end after 200: old word cut.
	in := "Build me " + long + "tracker. Then more."
	got, ok := PickSummary(in)
	if !ok || got != secrets.CutWords(strings.TrimSpace(in), MaxSummary) {
		t.Errorf("long sentence: got %q", got)
	}
	// One sentence over 200 runes with no end: old word cut.
	in = "Build me " + long + "tracker"
	got, _ = PickSummary(in)
	if got != secrets.CutWords(in, MaxSummary) || utf8.RuneCountInString(got) > MaxSummary {
		t.Errorf("no end: got %q", got)
	}
	// A sentence of exactly 200 runes is kept whole.
	s200 := strings.Repeat("a", 4) + strings.Repeat(" bbb", 48) + " cc."
	if n := utf8.RuneCountInString(s200); n != 200 {
		t.Fatalf("setup: %d", n)
	}
	if got, _ := PickSummary(s200 + " Next one."); got != s200 {
		t.Errorf("200 runes: got %q", got)
	}
}

func TestPickSummaryMarker(t *testing.T) {
	// A marker already in the text survives redaction; the sentence after it ends the summary.
	m := secrets.Marker("some-rule")
	got, ok := PickSummary("Deploy with the key " + m + " to the server. Then check it.")
	if !ok || got != "Deploy with the key "+m+" to the server." {
		t.Fatalf("got %q", got)
	}

	// Punctuation inside a marker is not a sentence end.
	s := "Use the key [redacted: a. b? c!] for the build tool. Later text."
	if got, ok := firstSentence(s, MaxSummary); !ok || got != "Use the key [redacted: a. b? c!] for the build tool." {
		t.Errorf("marker punctuation: got %q", got)
	}
	// A marker right before the full stop: the stop is the end.
	s = "Rotate [redacted: x]. Then go on."
	if got, _ := firstSentence(s, MaxSummary); got != "Rotate [redacted: x]." {
		t.Errorf("boundary: got %q", got)
	}
	// A marker straddling 200 runes is never split by the fallback.
	s = strings.Repeat("word ", 38) + "[redacted: some-long-rule-name] tail text here and more"
	got, _ = PickSummary(s)
	if strings.Contains(got, "[redacted") && !strings.HasSuffix(got, "]") {
		t.Errorf("partial marker: %q", got)
	}
}
