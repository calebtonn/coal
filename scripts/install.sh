#!/bin/sh
# Install the coal binary from a GitHub release. No Go toolchain, no sudo.
#
#   curl --proto '=https' --tlsv1.2 -fsSL https://github.com/calebtonn/coal/releases/latest/download/install.sh | sh
#
# Environment:
#   COAL_VERSION        release tag to install, for example v0.1.0. Default: the latest release.
#   COAL_INSTALL_DIR    where to put the binary. Default: $HOME/.local/bin.
#   COAL_DOWNLOAD_BASE  where checksums.txt and the archives are, instead of GitHub
#                       Releases: an https:// URL, a file:// URL, an existing local
#                       directory, or an http:// URL on this machine (127.0.0.1,
#                       localhost, [::1]). Anything else is refused. CI points it at
#                       the snapshot build in dist/. COAL_VERSION is not needed with it.
#
# POSIX sh, written to run on stock macOS /bin/sh and on Linux with BSD or GNU
# tools. The archive is verified against checksums.txt (SHA-256) before anything
# is installed; a mismatch stops the install and leaves the install directory
# untouched. The checksum comes from the same release as the archive, so it
# catches a corrupt or truncated download, not a tampered release. When the GitHub CLI is installed and logged in, the archive's build
# attestation is verified too, and a failure stops the install. ADR-021 says why
# releases and this script are the install path.
#
# Everything runs inside main, called on the last line, so a download cut off
# part way through never executes a half-read script.

repo="calebtonn/coal"

say() { printf '%s\n' "$*"; }
die() {
	printf 'install.sh: %s\n' "$*" >&2
	exit 1
}

need() { command -v "$1" >/dev/null 2>&1 || die "$1 is required but not found"; }

# Remote downloads are https only, with no downgrade on redirect.
get() { curl --proto '=https' --tlsv1.2 --proto-redir '=https' -fsSL "$@"; }

# fetch <file name> <destination>: from $base, a URL or a directory.
fetch() {
	case "$base" in
	https://*) get "$base/$1" -o "$2" || die "download failed: $base/$1" ;;
	http://*) curl --proto '=http' --noproxy '*' --max-redirs 0 -fsSL "$base/$1" -o "$2" || die "download failed: $base/$1" ;;
	file://*) cp "${base#file://}/$1" "$2" || die "cannot read ${base#file://}/$1" ;;
	*) cp "$base/$1" "$2" || die "cannot read $base/$1" ;;
	esac
}

# Verify the build attestation of $1 when it can be done. Prints what happened.
# Only the project's own GitHub release is checked; a local or custom source has
# no attestation to find.
verify_provenance() {
	if [ -n "${COAL_DOWNLOAD_BASE:-}" ]; then
		say "Provenance not verified (custom download source); the checksum was checked."
		return 0
	fi
	if ! command -v gh >/dev/null 2>&1; then
		say "Provenance not verified (the GitHub CLI, gh, is not installed); the checksum was checked."
		return 0
	fi
	if ! gh auth status >/dev/null 2>&1 || ! gh attestation verify --help >/dev/null 2>&1; then
		say "Provenance not verified (gh is not logged in, or too old for 'gh attestation'); the checksum was checked."
		return 0
	fi
	if gh attestation verify "$1" --repo "$repo" >/dev/null 2>&1; then
		say "Provenance verified (gh attestation verify)"
	else
		die "gh attestation verify failed for $(basename "$1"); this download was not built by $repo's release workflow. Nothing was installed.
This is usually a corrupt download: run the install command again. If it keeps
failing, please report it at https://github.com/$repo/issues"
	fi
}

main() {
	set -eu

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
	if [ -n "$base" ]; then
		case "$base" in
		https://* | file://*) ;;
		http://*)
			# Plain http only to this machine, and not through a user@host trick.
			authority=${base#http://}
			authority=${authority%%/*}
			case "$authority" in
			*@*) die "COAL_DOWNLOAD_BASE has user information in its host; refusing: $base" ;;
			esac
			case "$authority" in
			127.0.0.1:*) port=${authority#127.0.0.1:} ;;
			localhost:*) port=${authority#localhost:} ;;
			"[::1]":*) port=${authority#"[::1]":} ;;
			*) die "COAL_DOWNLOAD_BASE may use http:// only for 127.0.0.1, localhost or [::1], with a numeric port; use https://: $base" ;;
			esac
			case "$port" in
			"" | *[!0-9]*) die "COAL_DOWNLOAD_BASE http:// URL must include a numeric port: $base" ;;
			esac
			;;
		*) [ -d "$base" ] || die "COAL_DOWNLOAD_BASE must be an https:// URL, a file:// URL, an existing directory, or a loopback http:// URL: $base" ;;
		esac
	else
		tag=${COAL_VERSION:-}
		if [ -n "$tag" ] && ! printf '%s\n' "$tag" | grep -Eq '^v?[0-9A-Za-z.+-]+$'; then
			die "COAL_VERSION may hold only letters, digits and . + - (for example v0.1.0)"
		fi
		if [ -z "$tag" ]; then
			# /releases/latest redirects to /releases/tag/<tag>; reading the final URL
			# avoids the API and its rate limit.
			url=$(get -o /dev/null -w '%{url_effective}' "https://github.com/$repo/releases/latest") ||
				die "could not look up the latest release of $repo; is there one yet? Set COAL_VERSION to pick a tag"
			tag=${url##*/}
			case "$tag" in v[0-9]*) ;; *) die "could not read the latest release tag from $url" ;; esac
		fi
		case "$tag" in v*) ;; *) tag="v$tag" ;; esac
		base="https://github.com/$repo/releases/download/$tag"
	fi
	base=${base%/}

	work=$(mktemp -d "${TMPDIR:-/tmp}/coal-install.XXXXXX") || die "could not create a temporary directory"
	install_tmp=
	trap 'rm -rf "$work"; [ -n "$install_tmp" ] && rm -f "$install_tmp"' EXIT
	trap 'exit 1' HUP INT TERM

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
Nothing was installed.
This is usually a corrupt download: run the install command again. If it keeps
failing, please report it at https://github.com/$repo/issues"
	fi
	say "Checksum OK ($archive)"
	verify_provenance "$work/$archive"

	mkdir "$work/x"
	tar -xzf "$work/$archive" -C "$work/x" coal || die "could not unpack $archive"
	[ -f "$work/x/coal" ] || die "$archive does not hold a coal binary"

	dir=${COAL_INSTALL_DIR:-$HOME/.local/bin}
	mkdir -p "$dir" || die "cannot create $dir; set COAL_INSTALL_DIR to a directory you can write to"
	# Absolute, so the PATH advice below works from any directory.
	dir=$(cd "$dir" && pwd) || die "cannot enter $dir"
	# mv would move the binary into a directory of that name instead of
	# replacing a file, so refuse before writing anything.
	if [ -d "$dir/coal" ]; then
		die "$dir/coal is a directory, not the coal program; move or remove it, or set COAL_INSTALL_DIR to another directory. Nothing was installed."
	fi
	# Copy beside the target, then rename, so a running coal is never overwritten in place.
	install_tmp=$(mktemp "$dir/.coal.XXXXXX") || die "cannot write to $dir; set COAL_INSTALL_DIR to a directory you can write to"
	if ! { cp "$work/x/coal" "$install_tmp" && chmod 755 "$install_tmp" && mv -f "$install_tmp" "$dir/coal"; }; then
		rm -f "$install_tmp"
		install_tmp=
		die "could not install to $dir/coal"
	fi
	install_tmp=

	# Say "Installed" only once the installed binary runs and reports a version.
	if ! installed_version=$("$dir/coal" version 2>&1); then
		die "the file was copied to $dir/coal, but it did not run: $installed_version
If this is an upgrade, the previous coal was replaced by this one. Run the install
command again. If it keeps failing, please report it at https://github.com/$repo/issues"
	fi
	say "Installed $installed_version to $dir/coal"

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
}

main "$@"
