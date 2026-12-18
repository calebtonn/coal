package fold

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/calebtonn/coal/internal/app"
	"github.com/calebtonn/coal/internal/capture"
)

func (v *env) capture(name, body string) {
	v.t.Helper()
	full := filepath.Join(v.project, name)
	os.MkdirAll(filepath.Dir(full), 0o755)
	if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
		v.t.Fatal(err)
	}
	v.send("post-tool-use-write.json", "PostToolUse", func(e *capture.Event) { e.Path = full })
}

func (v *env) artifacts() int {
	n := 0
	for _, m := range v.all() {
		n += len(m.Artifacts)
	}
	return n
}

func (v *env) start() {
	v.send("session-start.json", "SessionStart", nil)
	v.send("user-prompt-submit.json", "UserPromptSubmit", nil)
}

func TestCaptureDefaultAcceptsSource(t *testing.T) {
	for _, name := range []string{"main.go", "app.ts", "q.sql", "Dockerfile", "Makefile", "README.MD", "src/deep/x.go", "docs/notes.txt"} {
		v := setup(t)
		v.start()
		v.capture(name, "text")
		if v.artifacts() != 1 {
			t.Errorf("%s not captured by default", name)
		}
	}
}

func TestCaptureDefaultRejects(t *testing.T) {
	names := []string{
		"node_modules/x/index.js", "vendor/a.go", "dist/app.js", "build/out.js", ".next/s.js", "target/debug.rs",
		"Node_Modules/x.js", "src/build/gen.go", "out/a.txt", "coverage/lcov.info",
		"go.sum", "package-lock.json", "Cargo.lock", "yarn.lock", "x.lock", "app.min.js", "style.min.css", "app.js.map",
		"a.sqlite", "a.db", "pic.png", "doc.pdf", "a.zip", "a.exe", "lib.dylib", "lib.so", "font.woff2",
		".env", ".env.local", "prod.env", "server.key", "cert.pem", "keystore.jks", "id_ed25519", "id_rsa", "id_rsa.pub",
		".netrc", ".npmrc", "terraform.tfvars", "service-account-prod.json", "aws-credentials.txt", "sub/.env",
	}
	for _, name := range names {
		v := setup(t)
		v.start()
		v.capture(name, "text")
		if n := len(v.all()); n != 0 || v.artifacts() != 0 {
			t.Errorf("%s was captured (%d manifests)", name, n)
		}
	}
}

func TestCaptureRejectsNUL(t *testing.T) {
	for _, name := range []string{"data.txt", "fake.go", "blob"} {
		v := setup(t)
		v.start()
		v.capture(name, "head\x00tail")
		if len(v.all()) != 0 {
			t.Errorf("%s with a NUL byte was captured", name)
		}
	}
	// A NUL after the first 8 KiB is not looked for.
	v := setup(t)
	v.start()
	v.capture("big.txt", strings.Repeat("a", 8192)+"\x00")
	if v.artifacts() != 1 {
		t.Error("NUL past 8 KiB should not reject")
	}
}

func TestCaptureSymlinkToDenied(t *testing.T) {
	v := setup(t)
	v.start()
	os.MkdirAll(filepath.Join(v.project, "node_modules"), 0o755)
	os.WriteFile(filepath.Join(v.project, "node_modules", "a.js"), []byte("x"), 0o644)
	os.WriteFile(filepath.Join(v.project, ".env"), []byte("K=v"), 0o644)
	for link, target := range map[string]string{"linked.js": "node_modules/a.js", "notes.txt": ".env"} {
		if err := os.Symlink(filepath.Join(v.project, target), filepath.Join(v.project, link)); err != nil {
			t.Skip(err)
		}
		full := filepath.Join(v.project, link)
		v.send("post-tool-use-write.json", "PostToolUse", func(e *capture.Event) { e.Path = full })
	}
	if len(v.all()) != 0 {
		t.Error("symlink to a denied file was captured")
	}
}

func TestCaptureParentNamedBuild(t *testing.T) {
	for _, parent := range []string{"build", "target"} {
		base, _ := filepath.EvalSymlinks(t.TempDir())
		t.Setenv("HOME", filepath.Join(base, "home"))
		t.Setenv("CLAUDE_CONFIG_DIR", "")
		project := filepath.Join(base, parent, "budget")
		os.MkdirAll(filepath.Join(project, ".git"), 0o755)
		a, err := app.Open(filepath.Join(base, "coal"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { a.Close() })
		v := &env{t, a, project}
		v.start()
		v.capture("main.go", "x")
		if v.artifacts() != 1 {
			t.Errorf("project under %s/ not captured", parent)
		}
	}
}

func TestCaptureExplicitEmptyList(t *testing.T) {
	v := setup(t)
	writeConfig(t, v, `{"captureExtensions": []}`)
	v.start()
	v.capture("main.go", "x")
	v.capture("README.md", "x")
	if len(v.all()) != 0 {
		t.Error("empty captureExtensions should capture nothing")
	}
}

func TestCaptureExplicitListKeepsSafety(t *testing.T) {
	v := setup(t)
	writeConfig(t, v, `{"captureExtensions": ["env", "key", "txt"]}`)
	v.start()
	v.capture(".env", "K=v")
	v.capture("server.key", "k")
	v.capture("bin.txt", "a\x00b")
	if len(v.all()) != 0 {
		t.Error("explicit list captured a secret or binary file")
	}
	v.capture("ok.txt", "fine")
	if v.artifacts() != 1 {
		t.Error("ok.txt not captured")
	}
}
