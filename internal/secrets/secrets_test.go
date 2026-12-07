package secrets

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

func rep(c string, n int) string { return strings.Repeat(c, n) }

// Every rule has a positive sample, which RedactText must remove and
// Scan must name, and a negative one, which must come back unchanged.
var cases = []struct {
	rule     string
	pos, neg string
}{
	{"sk- key", "key sk-ant-api03-abcdefghijklmnopqrstuvwxyz0123 here", "class .sk-circle-bounce-delay-animation and task-sk-20251104abcdefghijklmnop"},
	{"Stripe key", "STRIPE=sk_live_4eC39HqLyjWDarjtT1zdp7dc", "sk_live_short and task_sk_live_ids"},
	{"Stripe key", "rk_test_" + rep("a1", 12), "rk_prod_" + rep("a1", 12)},
	{"Stripe key", "pk_live_" + rep("Z9", 12), "pk_test_" + rep("Z9", 12)},
	{"Slack token", "SLACK=" + "xoxb-" + "123456789012-abc", "xox is not a token, nor is xoxz-1"},
	{"GitHub token", "ghp_" + rep("a", 36), "ghp_short and ghx_" + rep("a", 36)},
	{"GitLab token", "glpat-" + rep("z", 20), "glpat-short"},
	{"npm token", "npm_" + rep("x", 36), "npm_" + rep("x", 10)},
	{"PyPI token", "pypi-" + rep("A", 60), "pypi-" + rep("A", 10)},
	{"AWS access key", "AKIAABCDEFGHIJKLMNOP", "AKIA-short and akiaabcdefghijklmnop"},
	{"AWS temporary key", "ASIAIOSFODNN7EXAMPLE", "ASIA is a region and ASIAN"},
	{"Google API key", "AIzaSyA-" + rep("b", 8) + "C3d4E5f6G7h8I9j0K1l2M3n4", "AIza" + rep("9", 35)},
	{"SendGrid key", "SG." + rep("a", 22) + "." + rep("B", 43), "SG.short.short and SGX.aaaa"},
	{"Twilio key", "AC" + "0123456789abcdef0123456789abcdef", "AC0123 and ACE" + rep("0", 5)},
	{"Twilio key", "SK" + "fedcba9876543210fedcba9876543210", "SK" + rep("0", 32)},
	{"Azure storage key", "DefaultEndpointsProtocol=https;AccountName=x;AccountKey=" + rep("Ab1+", 11) + "==;", "AccountKey is set elsewhere; AccountKey=short"},
	{"JWT", "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0." + rep("s", 43), "eyJ alone and eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.shortsignature123"},
	{"netrc password", "machine example.com login me password hunter2-secret", "Reset your password here.\npassword reset flow"},
	{"private key", "-----BEGIN RSA PRIVATE KEY-----\nMIIEowIBAAKCAQEA\n-----END RSA PRIVATE KEY-----", "-----BEGIN CERTIFICATE-----\nMIIB\n-----END CERTIFICATE-----"},
	{"Bearer token", "curl -H 'Authorization: Bearer " + "Zq81xLmP0aKd93TzQw" + "'", "Authorization: Bearer <token> and Authorization: Bearer ${TOKEN}"},
	{"URL credentials", "git clone https://alice:s3cr3tPw9@github.com/x/y.git", "postgres://user:password@localhost/db and https://example.com/a@b"},
	{"generic secret", `password = "hunter2hunter2"`, `const token = getToken()`},
	{"generic secret", `{"api_key": "k8s-9f3a2b7c1d"}`, `password = "${DB_PASSWORD}"`},
	{"generic secret", "client_secret: 'Zq81xLmP0aa'", `token = "<your-token>"`},
}

// Placeholders and prose the generic rules must leave alone.
var generic = []string{
	`password = "changeme"`, `password = "xxxxxxxx"`, `password = "CHANGEME"`, "PASSWORD=changeme",
	`token: "the user token goes here"`, `secret = "{{ secret }}"`, `PASSWORD = "${DB_PASS_VALUE}"`,
	"the password reset works", "token bucket algorithm", "const password = form.password.value",
	`<input type="password" placeholder="Enter your password">`, `password: "password"`,
	`token = os.environ["TOKEN_NAME"]`, `api_key = "<API_KEY>"`, `.token { color: red }`,
	`const token = getToken()`, "A password reset screen and the token bucket algorithm.",
}

func TestRules(t *testing.T) {
	for _, c := range cases {
		if got := Scan([]byte(c.pos), false); got != c.rule {
			t.Errorf("%s: Scan(pos) = %q", c.rule, got)
		}
		out, fired := RedactText(c.pos)
		if !slices.Contains(fired, c.rule) || !strings.Contains(out, "[redacted: "+c.rule+"]") {
			t.Errorf("%s: RedactText(pos) = %q, %v", c.rule, out, fired)
		}
		if got := Scan([]byte(c.neg), false); got != "" {
			t.Errorf("%s: Scan(neg %q) = %q", c.rule, c.neg, got)
		}
		if out, fired := RedactText(c.neg); out != c.neg || fired != nil {
			t.Errorf("%s: RedactText(neg) changed %q to %q, %v", c.rule, c.neg, out, fired)
		}
	}
	for _, g := range generic {
		if out, fired := RedactText(g); out != g || fired != nil {
			t.Errorf("RedactText(%q) = %q, %v", g, out, fired)
		}
	}
}

func TestRedactKeepsTheRestAndTheHost(t *testing.T) {
	out, fired := RedactText("clone https://alice:s3cr3tPw9@github.com/x/y.git now")
	if out != "clone https://[redacted: URL credentials]@github.com/x/y.git now" || !slices.Equal(fired, []string{"URL credentials"}) {
		t.Errorf("url: %q %v", out, fired)
	}
	out, _ = RedactText(`password = "hunter2hunter2" # dev`)
	if out != `password = "[redacted: generic secret]" # dev` {
		t.Errorf("generic: %q", out)
	}
	out, _ = RedactText("Authorization: Bearer " + "Zq81xLmP0aKd93TzQw")
	if out != "Authorization: Bearer [redacted: Bearer token]" {
		t.Errorf("bearer: %q", out)
	}
	out, _ = RedactText("machine h login me password hunter2-secret\nnext line")
	if out != "machine h login me password [redacted: netrc password]\nnext line" {
		t.Errorf("netrc: %q", out)
	}
	key := "-----BEGIN OPENSSH PRIVATE KEY-----\nb3BlbnNzaC1rZXk\n-----END OPENSSH PRIVATE KEY-----"
	out, _ = RedactText("before\n" + key + "\nafter")
	if out != "before\n[redacted: private key]\nafter" {
		t.Errorf("key: %q", out)
	}
	// A key with no footer, such as a cut prompt, goes to the end.
	out, _ = RedactText("here: -----BEGIN PRIVATE KEY-----\nMIIEvQIBADANB")
	if out != "here: [redacted: private key]" {
		t.Errorf("footerless key: %q", out)
	}
}

func TestIdempotentAndUnchanged(t *testing.T) {
	in := "Build a tracker with sk-ant-api03-abcdefghijklmnopqrstuvwxyz0123 and ghp_" + rep("q", 36)
	once, fired := RedactText(in)
	if twice, again := RedactText(once); twice != once || again != nil {
		t.Errorf("second pass changed %q to %q, %v", once, twice, again)
	}
	if len(fired) != 2 {
		t.Errorf("fired %v", fired)
	}
	plain := "Build a household budget tracker in HTML, with CSV export.\nNext step: add charts."
	if out, fired := RedactText(plain); out != plain || fired != nil {
		t.Errorf("plain text changed: %q %v", out, fired)
	}
}

func TestNotInTests(t *testing.T) {
	jwt := "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0." + rep("s", 43)
	for _, body := range []string{jwt, `password = "hunter2hunter2"`, "Authorization: Bearer " + "Zq81xLmP0aKd93TzQw"} {
		if Scan([]byte(body), false) == "" || Scan([]byte(body), true) != "" {
			t.Errorf("%q: not exempt in tests", body)
		}
		if _, fired := RedactText(body); len(fired) == 0 {
			t.Errorf("%q: text is never exempt", body)
		}
	}
	if Scan([]byte("AKIAABCDEFGHIJKLMNOP"), true) == "" {
		t.Error("an AWS key in a test file must still count")
	}
}

func TestCuts(t *testing.T) {
	s := "aaa [redacted: sk- key] bbb"
	for n := 0; n <= len(s); n++ {
		for _, got := range []string{Cut(s, n), CutWords(s, n), Tail(s, n)} {
			if !utf8.ValidString(got) {
				t.Fatalf("n=%d: invalid utf-8 %q", n, got)
			}
			if strings.Contains(got, "[redacted") && !strings.Contains(got, "[redacted: sk- key]") ||
				strings.Contains(got, "key]") && !strings.Contains(got, "[redacted: sk- key]") {
				t.Errorf("n=%d: split marker in %q", n, got)
			}
		}
	}
	if got := Cut("héllo wörld", 5); got != "héllo" {
		t.Errorf("rune cut: %q", got)
	}
	if got := CutWords("one two three", 8); got != "one two" {
		t.Errorf("word cut: %q", got)
	}
}
