package store

import (
	"strings"
	"testing"

	"github.com/calebtonn/coal/internal/manifest"
)

func TestStripURIUserinfo(t *testing.T) {
	for in, want := range map[string]string{
		"https://alice:s3cr3t@github.com/x/y.git":                  "https://github.com/x/y.git",
		"postgres://admin:pw@db:5432/prod?x=1":                     "postgres://db:5432/prod?x=1",
		"https://ghp_" + strings.Repeat("q", 36) + "@github.com/x": "https://github.com/x",
		"ssh://git@github.com/x/y":                                 "ssh://git@github.com/x/y", // a user name alone is kept
		"file:///home/me/a@b.html":                                 "file:///home/me/a@b.html",
		"/home/me/notes.md":                                        "/home/me/notes.md",
		"https://example.com/a:b@c":                                "https://example.com/a:b@c", // not userinfo
		"https://u:p@h@evil/x":                                     "https://evil/x",            // @ inside the password
		"https://example.com/a@b":                                  "https://example.com/a@b",
		"https://alice@example.com/x":                              "https://alice@example.com/x",
	} {
		if got := StripURIUserinfo(in); got != want {
			t.Errorf("StripURIUserinfo(%q) = %q, want %q", in, got, want)
		}
		if got := CanonicalURI(in); strings.Contains(got, "s3cr3t") || strings.Contains(got, "ghp_") {
			t.Errorf("CanonicalURI(%q) = %q", in, got)
		}
	}
}

func TestRedactManifestStripsURIUserinfo(t *testing.T) {
	m := manifest.New("Budget", manifest.SourceUser, manifest.Provenance{Tool: "test"})
	m.Contexts = []manifest.Context{{Kind: "url", Key: "https://bob:hunter22@example.com/repo"}, {Kind: "path", Key: "/home/me/budget"}}
	m.Artifacts = []manifest.Artifact{{Title: "page", URI: "https://bob:hunter22@example.com/page.html"}}
	rules := RedactManifestRules(m)
	if len(rules) != 1 || rules[0] != "URI credentials" {
		t.Errorf("rules %v", rules)
	}
	if m.Contexts[0].Key != "https://example.com/repo" || m.Contexts[1].Key != "/home/me/budget" ||
		m.Artifacts[0].URI != "https://example.com/page.html" {
		t.Errorf("contexts %+v artifacts %+v", m.Contexts, m.Artifacts)
	}
}
