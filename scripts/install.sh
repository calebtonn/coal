#!/bin/sh
# Install the coal binary from a GitHub release. No Go toolchain, no sudo.
#
#   curl -fsSL https://raw.githubusercontent.com/calebtonn/coal/main/scripts/install.sh | sh
#
# Environment:
#   COAL_VERSION        release tag to install, for example v0.1.0. Default: the latest release.
#   COAL_INSTALL_DIR    where to put the binary. Default: $HOME/.local/bin.
#   COAL_DOWNLOAD_BASE  a URL or a local directory that holds checksums.txt and the
#                       archives, used instead of GitHub Releases. CI points it at the
#                       snapshot build in dist/. COAL_VERSION is not needed with it.
#
# POSIX sh, written to run on stock macOS /bin/sh and on Linux with BSD or GNU
# tools. The archive is verified against checksums.txt (SHA-256) before anything
# is installed; a mismatch stops the install and leaves the install directory
# untouched. ADR-021 says why releases and this script are the install path.
set -eu

repo="calebtonn/coal"

say() { printf '%s\n' "$*"; }
die() {
	printf 'install.sh: %s\n' "$*" >&2
	exit 1
}

need() { command -v "$1" >/dev/null 2>&1 || die "$1 is required but not found"; }

need uname
need tar
need curl
need awk
need mktemp

# Platform.
case "$(uname -s)" in
Darwin) os=darwin ;;
Linux) os=linux ;;
*) die "unsupported OS $(uname -s); coal has builds for macOS and Linux" ;;
esac
arch=$(uname -m)
case "$arch" in
x86_64 | amd64) arch=amd64 ;;
arm64 | aarch64) arch=arm64 ;;
*) die "unsupported CPU $arch; coal has builds for amd64 and arm64" ;;
esac
# A shell running under Rosetta reports x86_64 on an Apple silicon Mac. Use the
# native build.
if [ "$os" = darwin ] && [ "$arch" = amd64 ] &&
	[ "$(sysctl -n hw.optional.arm64 2>/dev/null || true)" = 1 ]; then
	arch=arm64
fi

# SHA-256 tool: shasum on macOS, sha256sum on Linux.
if command -v sha256sum >/dev/null 2>&1; then
	sha256() { sha256sum "$1" | awk '{print $1}'; }
elif command -v shasum >/dev/null 2>&1; then
	sha256() { shasum -a 256 "$1" | awk '{print $1}'; }
else
	die "neither sha256sum nor shasum found; cannot verify the download"
fi

# Where to download from.
base=${COAL_DOWNLOAD_BASE:-}
if [ -z "$base" ]; then
	tag=${COAL_VERSION:-}
	if [ -z "$tag" ]; then
		# /releases/latest redirects to /releases/tag/<tag>; reading the final URL
		# avoids the API and its rate limit.
		url=$(curl -fsSL -o /dev/null -w '%{url_effective}' "https://github.com/$repo/releases/latest") ||
			die "could not look up the latest release of $repo; is there one yet? Set COAL_VERSION to pick a tag"
		tag=${url##*/}
		case "$tag" in v[0-9]*) ;; *) die "could not read the latest release tag from $url" ;; esac
	fi
	case "$tag" in v*) ;; *) tag="v$tag" ;; esac
	base="https://github.com/$repo/releases/download/$tag"
fi
base=${base%/}

work=$(mktemp -d "${TMPDIR:-/tmp}/coal-install.XXXXXX") || die "could not create a temporary directory"
trap 'rm -rf "$work"' EXIT HUP INT TERM

# fetch <file name> <destination>
fetch() {
	case "$base" in
	http://* | https://*) curl -fsSL "$base/$1" -o "$2" || die "download failed: $base/$1" ;;
	file://*) cp "${base#file://}/$1" "$2" || die "cannot read ${base#file://}/$1" ;;
	*) cp "$base/$1" "$2" || die "cannot read $base/$1" ;;
	esac
}

say "Installing coal for $os/$arch"
fetch checksums.txt "$work/checksums.txt"

# The archive for this platform is whichever checksums.txt names with the
# suffix _<os>_<arch>.tar.gz, so the script needs no version in the file name.
archive=$(awk -v suffix="_${os}_${arch}.tar.gz" '
	{ n = length($2); s = length(suffix) }
	n > s && substr($2, n - s + 1) == suffix && $2 ~ /^coal_/ { print $2; exit }
' "$work/checksums.txt")
[ -n "$archive" ] || die "checksums.txt lists no build for $os/$arch"
case "$archive" in */* | .*) die "unexpected archive name in checksums.txt: $archive" ;; esac

fetch "$archive" "$work/$archive"

want=$(awk -v f="$archive" '$2 == f { print $1; exit }' "$work/checksums.txt")
[ -n "$want" ] || die "checksums.txt has no checksum for $archive"
got=$(sha256 "$work/$archive")
if [ "$want" != "$got" ]; then
	die "checksum mismatch for $archive
  expected $want
  got      $got
Nothing was installed."
fi
say "Checksum OK ($archive)"

mkdir "$work/x"
tar -xzf "$work/$archive" -C "$work/x" coal || die "could not unpack $archive"
[ -f "$work/x/coal" ] || die "$archive does not hold a coal binary"

dir=${COAL_INSTALL_DIR:-$HOME/.local/bin}
mkdir -p "$dir" || die "cannot create $dir; set COAL_INSTALL_DIR to a directory you can write to"
# Copy beside the target, then rename, so a running coal is never overwritten in place.
cp "$work/x/coal" "$dir/.coal.$$" || die "cannot write to $dir; set COAL_INSTALL_DIR to a directory you can write to"
chmod 755 "$dir/.coal.$$"
mv -f "$dir/.coal.$$" "$dir/coal"

say "Installed $("$dir/coal" version) to $dir/coal"

run=coal
case ":$PATH:" in
*":$dir:"*) ;;
*)
	run=$dir/coal
	# Print $HOME literally in the suggested line, so it works in any rc file.
	case "$dir" in
	"$HOME"/*) shown="\$HOME/${dir#"$HOME"/}" ;;
	*) shown=$dir ;;
	esac
	say ""
	say "$dir is not on your PATH. Add this line to your shell profile"
	say "(~/.zshrc on macOS, ~/.bashrc on most Linux), then open a new terminal:"
	say ""
	say "  export PATH=\"$shown:\$PATH\""
	;;
esac

say ""
say "Next:"
say "  $run init     # creates ~/.coal and prints the Claude Code and MCP setup steps"
