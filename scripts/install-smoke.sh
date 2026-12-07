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
