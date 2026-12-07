package secrets

import (
	"strings"
	"testing"
)

// Every rule redacts the whole secret: no piece of it of six characters or
// more (or the whole value, if shorter) is left in the output.
var secretCases = []struct {
	rule, text, secret string
}{
	{"sk- key", "key sk-ant-api03-abcdefghijklmnopqrstuvwxyz0123 end", "sk-ant-api03-abcdefghijklmnopqrstuvwxyz0123"},
	{"Stripe key", "k sk_live_4eC39HqLyjWDarjtT1zdp7dc end", "sk_live_4eC39HqLyjWDarjtT1zdp7dc"},
	{"Stripe key", "k pk_live_Z9Z9Z9Z9Z9Z9Z9Z9Z9Z9Z9Z9 end", "pk_live_Z9Z9Z9Z9Z9Z9Z9Z9Z9Z9Z9Z9"},
	{"Slack token", "use " + "xoxb-" + "123456789012-1234567890123-AbCdEfGhIjKlMnOpQrStUvWx now", "xoxb-" + "123456789012-1234567890123-AbCdEfGhIjKlMnOpQrStUvWx"},
	{"Slack token", "xoxp-" + "1111-2222-SECRETvalue99 now", "xoxp-" + "1111-2222-SECRETvalue99"},
	{"Slack token", "xoxa-" + "2-123456789012-AbCdEf end", "xoxa-" + "2-123456789012-AbCdEf"},
	{"Slack token", "xoxr-" + "123456789012-AbCdEf end", "xoxr-" + "123456789012-AbCdEf"},
	{"Slack token", "xoxe-" + "1-AbCdEf123456-ZzYyXx end", "xoxe-" + "1-AbCdEf123456-ZzYyXx"},
	{"Slack token", "xapp-" + "1-A0123456789-1234567890-abcdef0123456789abcdef end", "xapp-" + "1-A0123456789-1234567890-abcdef0123456789abcdef"},
	{"GitHub token", "t ghp_" + strings.Repeat("aB3", 12) + " end", "ghp_" + strings.Repeat("aB3", 12)},
	{"GitHub token", "t gho_" + strings.Repeat("aB3", 12) + " end", "gho_" + strings.Repeat("aB3", 12)},
	{"GitHub token", "t ghu_" + strings.Repeat("aB3", 12) + " end", "ghu_" + strings.Repeat("aB3", 12)},
	{"GitHub token", "t ghs_" + strings.Repeat("aB3", 12) + " end", "ghs_" + strings.Repeat("aB3", 12)},
	{"GitHub token", "t ghr_" + strings.Repeat("aB3", 12) + " end", "ghr_" + strings.Repeat("aB3", 12)},
	{"GitHub token", "t github_pat_11ABCDEFG0abcdefghijkl_MNOPQRSTUVWXYZ0123456789abcdefghijklmnopqrstuvwxyz0123456789 end", "github_pat_11ABCDEFG0abcdefghijkl_MNOPQRSTUVWXYZ0123456789abcdefghijklmnopqrstuvwxyz0123456789"},
	{"GitLab token", "t glpat-abcDEF123_ghiJKL456-mnoPQR end", "glpat-abcDEF123_ghiJKL456-mnoPQR"},
	{"npm token", "t npm_" + strings.Repeat("aZ9", 14) + " end", "npm_" + strings.Repeat("aZ9", 14)},
	{"PyPI token", "t pypi-" + strings.Repeat("AgEIcHlwaS5vcmc", 5) + " end", "pypi-" + strings.Repeat("AgEIcHlwaS5vcmc", 5)},
	{"AWS access key", "id AKIAABCDEFGHIJKLMNOP end", "AKIAABCDEFGHIJKLMNOP"},
	{"AWS temporary key", "id ASIAIOSFODNN7QWERTYU end", "ASIAIOSFODNN7QWERTYU"},
	{"AWS secret key", "set aws_secret_access_key = wJalrXUtnFEMI/K7MDENG/bPxRfiCYzzQQKEYa now", "wJalrXUtnFEMI/K7MDENG/bPxRfiCYzzQQKEYa"},
	{"AWS secret key", `AWS_SECRET_ACCESS_KEY="wJalrXUtnFEMI/K7MDENG/bPxRfiCYzzQQKEYa"`, "wJalrXUtnFEMI/K7MDENG/bPxRfiCYzzQQKEYa"},
	{"AWS secret key", "aws-secret-access-key: wJalrXUtnFEMI/K7MDENG/bPxRfiCYzzQQKEYa", "wJalrXUtnFEMI/K7MDENG/bPxRfiCYzzQQKEYa"},
	{"Google API key", "k AIzaSyA-1b2C3d4E5f6G7h8I9j0K1l2M3n4O5pQ end", "AIzaSyA-1b2C3d4E5f6G7h8I9j0K1l2M3n4O5pQ"},
	{"SendGrid key", "k SG." + strings.Repeat("aB1", 8) + "." + strings.Repeat("Cd2", 15) + " end", "SG." + strings.Repeat("aB1", 8) + "." + strings.Repeat("Cd2", 15)},
	{"Twilio key", "sid " + "AC" + "0123456789abcdef0123456789abcdef end", "AC" + "0123456789abcdef0123456789abcdef"},
	{"Twilio key", "sid " + "SK" + "fedcba9876543210fedcba9876543210 end", "SK" + "fedcba9876543210fedcba9876543210"},
	{"Azure storage key", "AccountName=x;AccountKey=" + strings.Repeat("Ab1+", 11) + "==;", strings.Repeat("Ab1+", 11) + "=="},
	{"JWT", "t eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0." + strings.Repeat("sQ3", 15) + " end", "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0." + strings.Repeat("sQ3", 15)},
	{"Bearer token", "Authorization: Bearer Zq81xLmP0aKd93TzQw.abc-def_ghi~jk+/= end", "Zq81xLmP0aKd93TzQw.abc-def_ghi~jk+/="},
	{"netrc password", "machine example.com login me password hunter2-secret!", "hunter2-secret!"},
	{"URL credentials", "git clone https://alice:s3cr3tPw9@github.com/x/y.git", "alice:s3cr3tPw9"},
	{"URL credentials", "postgres://admin:yourpass99@db/prod", "admin:yourpass99"},
	{"private key", "k -----BEGIN RSA PRIVATE KEY-----\nMIIEowIBAAKCAQEAxyz\nabcDEFghi123\n-----END RSA PRIVATE KEY----- end", "MIIEowIBAAKCAQEAxyz\nabcDEFghi123"},
	{"private key", "-----BEGIN PGP PRIVATE KEY BLOCK-----\n\nlQdGBFzzAAAAAAAAAAAAAAAA\nzzYYxxWWvvUUttSS\n-----END PGP PRIVATE KEY BLOCK-----", "lQdGBFzzAAAAAAAAAAAAAAAA\nzzYYxxWWvvUUttSS"},
	{"URL credentials", "postgres://admin:p@ss99word@db/prod", "admin:p@ss99word"},
	{"private key", "-----BEGIN RSA PRIVATE KEY-----\nProc-Type: 4,ENCRYPTED\nDEK-Info: AES-128-CBC,0123456789ABCDEF\n\nMIIEpAIBAAKCAQEAqwerty\nzxcvbnASDFGH\n-----END RSA PRIVATE KEY-----", "MIIEpAIBAAKCAQEAqwerty\nzxcvbnASDFGH\n-----END RSA PRIVATE KEY-----"},
	{"private key", "-----BEGIN OPENSSH PRIVATE KEY-----\nb3BlbnNzaC1rZXktdjEAAAAA\n\nQWERTYuiopASDFghjkl\n-----END OPENSSH PRIVATE KEY-----", "b3BlbnNzaC1rZXktdjEAAAAA\n\nQWERTYuiopASDFghjkl\n-----END OPENSSH PRIVATE KEY-----"},
	{"private key", "k -----BEGIN RSA PRIVATE KEY-----\r\nProc-Type: 4,ENCRYPTED\r\n\r\nMIIEpAIBAAKCAQEAqwerty\r\n\r\nzxcvbnASDFGH\r\n-----END RSA PRIVATE KEY-----\r\nafter", "MIIEpAIBAAKCAQEAqwerty\r\n\r\nzxcvbnASDFGH\r\n-----END RSA PRIVATE KEY-----"},
	{"private key", "-----BEGIN PGP PRIVATE KEY BLOCK-----\r\nVersion: x\r\n\r\nlQdGBFzzAAAAAAAAAAAA\r\n\r\nzzYYxxWWvvUUttSS\r\n-----END PGP PRIVATE KEY BLOCK-----", "lQdGBFzzAAAAAAAAAAAA\r\n\r\nzzYYxxWWvvUUttSS\r\n-----END PGP PRIVATE KEY BLOCK-----"},
	{"env assignment", "DB_PASSWORD=Hunter2xyz\nnext", "Hunter2xyz"},
	{"env assignment", "password=Hunter2xyz", "Hunter2xyz"},
	{"env assignment", "API_KEY=ab12CD34ef56 # comment", "ab12CD34ef56"},
	{"env assignment", "run --api-key=zz99YY88xx77", "zz99YY88xx77"},
	{"env assignment", "PASSWORD=mychangeme", "mychangeme"},
	{"generic secret", `api_key: "@Zx9f8e7d6c5b4a3"`, "@Zx9f8e7d6c5b4a3"},
	{"generic secret", `password = "mychangeme"`, "mychangeme"},
	{"generic secret", `{"api_key": "k8s-9f3a2b7c1d"}`, "k8s-9f3a2b7c1d"},
	{"generic secret", "client_secret: 'Zq81xLmP0aa'", "Zq81xLmP0aa"},
	{"env assignment", "SECRET_TOKEN = abc123def456ghi\nnext", "abc123def456ghi"},
	{"env assignment", "db_password: hunter2xyz", "hunter2xyz"},
	{"AWS secret key", "aws_secret_access_key=" + strings.Repeat("aB3/", 16) + " end", strings.Repeat("aB3/", 16)},
}

func survivor(out, secret string) string {
	if len(secret) < 6 {
		if strings.Contains(out, secret) {
			return secret
		}
		return ""
	}
	for i := 0; i+6 <= len(secret); i++ {
		if strings.Contains(out, secret[i:i+6]) {
			return secret[i : i+6]
		}
	}
	return ""
}

func TestNoSurvivors(t *testing.T) {
	seen := map[string]bool{}
	for _, c := range secretCases {
		seen[c.rule] = true
		out, fired := RedactText(c.text)
		if p := survivor(out, c.secret); p != "" {
			t.Errorf("%s: piece %q of the secret survives in %q (fired %v)", c.rule, p, out, fired)
		}
		if !strings.Contains(out, "[redacted: ") {
			t.Errorf("%s: no marker in %q", c.rule, out)
		}
	}
	for _, r := range Rules {
		if !seen[r.Name] {
			t.Errorf("rule %q has no no-survivor case", r.Name)
		}
	}
}

func TestPlaceholdersAreWholeValues(t *testing.T) {
	for _, s := range []string{`password = "changeme"`, `password: "EXAMPLE"`, `password = "xxx"`, `password = "***"`,
		`password = "<your password>"`, `password = "${DB_PASS}"`, `password = "{{ pw }}"`, "PASSWORD=changeme"} {
		if out, _ := RedactText(s); out != s {
			t.Errorf("%q changed to %q", s, out)
		}
	}
	for _, s := range []string{`password = "mychangeme"`, "postgres://admin:yourpass99@db/prod", `api_key: "@Zx9f8e7d6c5b4a3"`,
		`token = "example-key-123"`, `api_key = "your-api-key-here"`} {
		if out, _ := RedactText(s); out == s {
			t.Errorf("%q was not redacted", s)
		}
	}
}
