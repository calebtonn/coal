#!/bin/sh
# Clean-machine check for the install path (T12, ADR-021). Runs the installer
# against a directory of release artifacts, then follows the README quickstart
# to a recorded Intent Manifest. It needs no Go toolchain and refuses to run
# when one is on PATH, so a pass means the install path works without Go.
#
#   scripts/install-smoke.sh <dir with checksums.txt and the archives>
#
# Everything happens under a temporary HOME. Prints the elapsed seconds for the
# install-to-manifest part as "elapsed_seconds=N" on the last line.
set -eu

artifacts=${1:?usage: install-smoke.sh <artifact dir>}
repo=$(cd "$(dirname "$0")/.." && pwd)
artifacts=$(cd "$artifacts" && pwd)

if command -v go >/dev/null 2>&1; then
	echo "install-smoke.sh: a Go toolchain is on PATH ($(command -v go)); remove it first" >&2
	exit 2
fi

tmp=$(mktemp -d "${TMPDIR:-/tmp}/coal-smoke.XXXXXX")
# Use the symlink-resolved path. On macOS $TMPDIR is under /var, a symlink to
# /private/var, and coal resolves the project path in some places and not in
# others (#31); a path with no symlinks sidesteps that without hiding it.
tmp=$(cd "$tmp" && pwd -P)
trap 'rm -rf "$tmp"' EXIT
export HOME="$tmp/home"
mkdir -p "$HOME"
unset COAL_HOME COAL_INSTALL_DIR GOROOT GOPATH GOFLAGS

step() { printf '\n== %s\n' "$*"; }
start=$(date +%s)

step "installer refuses unsafe input (nothing may be installed)"
expect_fail() { # expect_fail <label> <env assignments...>
	label=$1
	shift
	if env "$@" sh "$repo/scripts/install.sh" >"$tmp/neg.out" 2>&1; then
		echo "installer accepted: $label" >&2
		exit 1
	fi
	echo "refused: $label"
}
neg="$tmp/neg-bin"
expect_fail "http:// to a remote host" COAL_INSTALL_DIR="$neg" COAL_DOWNLOAD_BASE=http://example.com/x
expect_fail "loopback http without a port" COAL_INSTALL_DIR="$neg" COAL_DOWNLOAD_BASE=http://127.0.0.1/x
expect_fail "user@host trick" COAL_INSTALL_DIR="$neg" COAL_DOWNLOAD_BASE=http://localhost:80@example.com/x
expect_fail "ftp://" COAL_INSTALL_DIR="$neg" COAL_DOWNLOAD_BASE=ftp://example.com/x
expect_fail "missing directory" COAL_INSTALL_DIR="$neg" COAL_DOWNLOAD_BASE="$tmp/nope"
expect_fail "bad COAL_VERSION" COAL_INSTALL_DIR="$neg" COAL_VERSION='v1;rm -rf'
mkdir "$tmp/tampered"
cp "$artifacts"/checksums.txt "$artifacts"/*.tar.gz "$tmp/tampered/"
for f in "$tmp"/tampered/*.tar.gz; do printf x >>"$f"; done
expect_fail "checksum mismatch" COAL_INSTALL_DIR="$neg" COAL_DOWNLOAD_BASE="$tmp/tampered"
grep -q 'issues' "$tmp/neg.out"
[ ! -e "$neg" ] || { echo "a refused install created $neg" >&2; exit 1; }

step "install: relative COAL_INSTALL_DIR, loopback http"
(cd "$tmp" && python3 -u -m http.server 0 --bind 127.0.0.1 --directory "$artifacts" >"$tmp/http.log" 2>&1 & echo $! >"$tmp/http.pid")
port=
i=0
while [ -z "$port" ] && [ $i -lt 50 ]; do
	port=$(sed -n 's/.*port \([0-9][0-9]*\).*/\1/p' "$tmp/http.log" | head -1)
	i=$((i + 1))
	[ -n "$port" ] || sleep 0.1
done
if [ -n "$port" ]; then
	(cd "$tmp" && COAL_INSTALL_DIR=rel-bin COAL_DOWNLOAD_BASE="http://127.0.0.1:$port" sh "$repo/scripts/install.sh") | tee "$tmp/rel.out"
	[ -x "$tmp/rel-bin/coal" ]
else
	echo "no python3 http server; skipping the loopback http check"
fi
kill "$(cat "$tmp/http.pid" 2>/dev/null)" 2>/dev/null || true

step "installer refuses a loopback http redirect to another host"
python3 -c 'import http.server, sys
from pathlib import Path
d = Path(sys.argv[1])
class H(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        self.send_response(302)
        self.send_header("Location", "http://example.com" + self.path)
        self.end_headers()
    def log_message(self, *args):
        pass
s = http.server.HTTPServer(("127.0.0.1", 0), H)
(d / "redir.port").write_text(str(s.server_address[1]))
s.handle_request()
' "$tmp" &
echo $! >"$tmp/redir.pid"
i=0
rport=
while [ -z "$rport" ] && [ $i -lt 50 ]; do
	[ -f "$tmp/redir.port" ] && rport=$(cat "$tmp/redir.port")
	i=$((i + 1))
	[ -n "$rport" ] || sleep 0.1
done
if [ -n "$rport" ]; then
	expect_fail "loopback http redirect to another host" COAL_INSTALL_DIR="$neg" COAL_DOWNLOAD_BASE="http://127.0.0.1:$rport"
else
	echo "no python3 redirect server; skipping the loopback redirect check"
fi
kill "$(cat "$tmp/redir.pid" 2>/dev/null)" 2>/dev/null || true
wait "$(cat "$tmp/redir.pid" 2>/dev/null)" 2>/dev/null || true

step "installer refuses a destination that is a directory"
isdir="$tmp/isdir-bin"
mkdir -p "$isdir/coal"
expect_fail "COAL_INSTALL_DIR/coal is a directory" COAL_INSTALL_DIR="$isdir" COAL_DOWNLOAD_BASE="$artifacts"
grep -q 'is a directory' "$tmp/neg.out" || { echo "no directory message:" >&2; cat "$tmp/neg.out" >&2; exit 1; }
[ -d "$isdir/coal" ] && [ -z "$(ls -A "$isdir/coal")" ] || { echo "the directory $isdir/coal was changed" >&2; exit 1; }

step "no Installed line when the installed binary does not run"
bad="$tmp/badver"
mkdir -p "$bad/x"
os=$(uname -s | tr 'A-Z' 'a-z')
case $(uname -m) in x86_64 | amd64) arch=amd64 ;; arm64 | aarch64) arch=arm64 ;; *) arch=unknown ;; esac
cp "$artifacts"/checksums.txt "$bad/"
printf '#!/bin/sh\necho "coal: boom" >&2\nexit 3\n' >"$bad/x/coal"
chmod 755 "$bad/x/coal"
name=$(awk -v s="_${os}_${arch}.tar.gz" '{ n = length($2) } n > length(s) && substr($2, n - length(s) + 1) == s && $2 ~ /^coal_/ { print $2; exit }' "$artifacts/checksums.txt")
(cd "$bad/x" && tar -czf "../$name" coal)
if command -v sha256sum >/dev/null 2>&1; then sum=$(sha256sum "$bad/$name" | awk '{print $1}'); else sum=$(shasum -a 256 "$bad/$name" | awk '{print $1}'); fi
awk -v n="$name" -v s="$sum" '$2 == n { print s "  " n; next } { print }' "$artifacts/checksums.txt" >"$bad/checksums.txt"
badbin="$tmp/badver-bin"
expect_fail "installed binary fails its version check" COAL_INSTALL_DIR="$badbin" COAL_DOWNLOAD_BASE="$bad"
if grep -q '^Installed ' "$tmp/neg.out"; then echo "printed Installed although the version check failed:" >&2; cat "$tmp/neg.out" >&2; exit 1; fi
grep -q 'did not run' "$tmp/neg.out" || { echo "no version-check message:" >&2; cat "$tmp/neg.out" >&2; exit 1; }

step "install: curl | sh equivalent"
COAL_DOWNLOAD_BASE=$artifacts sh "$repo/scripts/install.sh"

# README: the installer's default directory is not on PATH on a clean machine,
# and it prints the line to add. Do what it says.
PATH="$HOME/.local/bin:$PATH"
export PATH

step "coal version"
coal version

step "README: coal init"
coal init | tee "$tmp/init.out"
grep -q 'adapter install claude-code --settings' "$tmp/init.out"
grep -q '"mcpServers"' "$tmp/init.out"

step "README: coal adapter install claude-code --settings <file>"
settings="$tmp/claude-settings.json"
coal adapter install claude-code --settings "$settings"
grep -q 'hook session-start' "$settings"

step "README: record a manifest with coal new, then see it with coal find"
project="$tmp/project/budget"
mkdir -p "$project"
(cd "$project" && coal new --intent "build a budget tracker" && coal find) | tee "$tmp/find.out"
grep -q 'budget tracker' "$tmp/find.out"

step "coal validate every manifest"
set -- "$HOME"/.coal/manifests/*.json
[ -f "$1" ] || { echo "no manifest was written" >&2; exit 1; }
coal validate "$@"

elapsed=$(($(date +%s) - start))

# Not part of the README path: what the Claude Code hooks do. Feed the recorded
# payloads to `coal hook`, as scripts/replay-session.sh does, and check that a
# manifest with the HTML as an artifact comes out.
step "hooks: replay a recorded Claude Code session"
hproj="$tmp/hookproj/budget"
mkdir -p "$hproj"
git -C "$hproj" init -q
printf '<h1>Budget</h1>\n' >"$hproj/budget.html"
for pair in session-start:session-start user-prompt-submit:user-prompt-submit \
	post-tool-use:post-tool-use-write stop:stop session-end:session-end; do
	hook=${pair%%:*}
	file=${pair#*:}
	sed "s#/PROJECT/budget#$hproj#g" "$repo/testdata/claude-code/$file.json" | coal hook "$hook" >/dev/null
done
coal queue drain
set -- "$HOME"/.coal/manifests/*.json
coal validate "$@"
coal find budget

echo
echo "elapsed_seconds=$elapsed"
