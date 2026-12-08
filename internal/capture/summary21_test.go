package capture

import "testing"

func TestIsContinuationAndRealPrompt(t *testing.T) {
	cases := []struct {
		in         string
		real, cont bool
	}{
		{"continue", true, true},
		{"yes please", true, true},
		{"ok go ahead", true, true},
		{"Continue.", true, true},
		{"???", true, false},
		{"...", true, false},
		{"👍", true, false},
		{"", false, false},
		{"   ", false, false},
		{"/compact", false, false},
		{"<system-reminder>x</system-reminder>", false, false},
		{"Build me a todo app", true, false},
		{"fix the bug", true, false},
	}
	for _, c := range cases {
		if got := IsRealPrompt(c.in); got != c.real {
			t.Errorf("IsRealPrompt(%q) = %v, want %v", c.in, got, c.real)
		}
		if got := IsContinuation(c.in); got != c.cont {
			t.Errorf("IsContinuation(%q) = %v, want %v", c.in, got, c.cont)
		}
	}
}
