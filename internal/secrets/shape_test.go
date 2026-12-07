package secrets

import (
	"slices"
	"strings"
	"testing"
)

// Ordinary prose that uses the words password, token, secret and key comes
// back byte-identical.
var prose = []string{
	"Fix the login page so the password reset works",
	"Add a login form; the password field needs a show button.",
	"machine learning login password reset flow",
	"The default password policy requires 12 characters.",
	"default login page: ask for the password again",
	"Rotate the API key and the token before the secret expires.",
	"Store the secret key in the vault, not in the repo.",
	"tokenizer: bert-base-uncased",
	`tokenizer: "bert-base-uncased"`,
	`secret_sauce = "tomato-and-basil-blend"`,
	`secrets = "tomato-and-basil-blend"`,
	`token_type: "bearer-flavoured"`,
	"Next step: finish the password strength meter and the token refresh.",
}

func TestProseUnchanged(t *testing.T) {
	for _, p := range prose {
		if out, fired := RedactText(p); out != p || fired != nil {
			t.Errorf("RedactText(%q) = %q, %v", p, out, fired)
		}
		if got := Scan([]byte(p), false); got != "" {
			t.Errorf("Scan(%q) = %q", p, got)
		}
	}
}

// RedactText is idempotent: a second pass changes nothing and fires no
// rule, for every positive and negative example and every prose line.
func TestIdempotentEverySample(t *testing.T) {
	var all []string
	for _, c := range cases {
		all = append(all, c.pos, c.neg)
	}
	all = append(all, generic...)
	all = append(all, prose...)
	all = append(all,
		"machine h login me password hunter2-secret\nnext line",
		"prefix machine h login me password hunter2-secret and sk-ant-api03-abcdefghijklmnopqrstuvwxyz0123",
		"-----BEGIN PRIVATE KEY-----\nMIIE sk-ant-api03-abcdefghijklmnopqrstuvwxyz0123\n-----END PRIVATE KEY-----",
		"here: -----BEGIN PRIVATE KEY-----\nMIIEvQIBADANB",
		"password = \"[redacted: generic secret]\" and password [redacted: netrc password]",
		"machine h login me password [redacted: netrc password]",
	)
	for _, in := range all {
		once, _ := RedactText(in)
		twice, again := RedactText(once)
		if twice != once || again != nil {
			t.Errorf("not idempotent for %q: %q -> %q, %v", in, once, twice, again)
		}
	}
}

func TestNetrcShape(t *testing.T) {
	for _, in := range []string{
		"machine example.com login me password hunter2-secret",
		"default login me password s3cr3tvalue",
		"  machine h password s3cr3tvalue",
		"machine h login me account acc port 21 password s3cr3tvalue",
		"line one\nmachine h login me password s3cr3tvalue\nline three",
	} {
		out, fired := RedactText(in)
		if !slices.Equal(fired, []string{"netrc password"}) || strings.Contains(out, "s3cr3t") || strings.Contains(out, "hunter2") {
			t.Errorf("%q -> %q, %v", in, out, fired)
		}
	}
	// Not at the start of a line, or not netrc tokens.
	for _, in := range []string{
		"see machine h login me password s3cr3tvalue in the file",
		"default password s3cr3tvalue",
		"machine learning login password reset",
	} {
		if out, fired := RedactText(in); out != in || fired != nil {
			t.Errorf("%q -> %q, %v", in, out, fired)
		}
	}
}

func TestGenericKeyAnchoring(t *testing.T) {
	for _, in := range []string{
		`client_secret: "Zq81xLmP0aa"`, `db_password = "hunter2hunter2"`, `api_key_value = "k8s-9f3a2b7c1d"`,
		`secret-key: "k8s-9f3a2b7c1d"`, `access-token-value: "k8s-9f3a2b7c1d"`, `"token": "k8s-9f3a2b7c1d"`,
		`API_KEY = 'k8s-9f3a2b7c1d'`, `secret_key = "k8s-9f3a2b7c1d"`,
	} {
		if out, fired := RedactText(in); !slices.Contains(fired, "generic secret") || strings.Contains(out, "k8s-9f3a") || strings.Contains(out, "hunter2") || strings.Contains(out, "Zq81") {
			t.Errorf("%q -> %q, %v", in, out, fired)
		}
	}
	for _, in := range []string{
		`tokenizer: "bert-base-uncased"`, `secret_sauce = "tomato-and-basil"`, `token_type: "bearer-flavour"`,
		`password_hint = "my first pet name"`, `secrets_dir = "/var/lib/secrets"`, `key_secret_name = "k8s-9f3a2b7c1d"`,
	} {
		if out, fired := RedactText(in); out != in || fired != nil {
			t.Errorf("%q -> %q, %v", in, out, fired)
		}
	}
}

func TestNoSpanTouchesAMarker(t *testing.T) {
	// A marker is never matched by a rule, nor split by one.
	in := "password [redacted: netrc password] works and token = \"[redacted: sk- key]\""
	if out, fired := RedactText(in); out != in || fired != nil {
		t.Errorf("%q -> %q, %v", in, out, fired)
	}
	// A key that swallows an earlier marker becomes one marker.
	out, _ := RedactText("-----BEGIN PRIVATE KEY-----\nMII sk-ant-api03-abcdefghijklmnopqrstuvwxyz0123\n-----END PRIVATE KEY-----")
	if out != "[redacted: private key]" {
		t.Errorf("key with marker inside: %q", out)
	}
}

func TestFooterlessKeyStops(t *testing.T) {
	for in, want := range map[string]string{
		"a -----BEGIN PRIVATE KEY-----\nMIIEvQ\n\nnext paragraph":               "a [redacted: private key]\n\nnext paragraph",
		"-----BEGIN PRIVATE KEY-----\nMIIEvQ\n@@ -1 +1 @@\nkept":                "[redacted: private key]\n@@ -1 +1 @@\nkept",
		"-----BEGIN PRIVATE KEY-----\nMIIEvQ\ndiff --git a/x b/x\nkept":         "[redacted: private key]\ndiff --git a/x b/x\nkept",
		`"k": "-----BEGIN PRIVATE KEY-----\nMIIEvQ",` + "\nnext line":           `"k": "[redacted: private key]",` + "\nnext line",
		"-----BEGIN PRIVATE KEY-----\nMIIEvQ\n-----END PRIVATE KEY-----\nafter": "[redacted: private key]\nafter",
		"-----BEGIN PRIVATE KEY-----\nMIIEvQ":                                   "[redacted: private key]",
	} {
		if out, _ := RedactText(in); out != want {
			t.Errorf("%q -> %q, want %q", in, out, want)
		}
	}
}
