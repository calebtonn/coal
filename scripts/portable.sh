# shellcheck shell=bash
# Sourced by sandbox-guard.sh. Portable helpers so the scripts run on stock
# macOS (bash 3.2, BSD userland) as well as Linux: no realpath -m, no
# coproc, no exec {fd}, no timeout, no date +%N.

# abspath <path>: absolute, normalized path; the path need not exist. The
# deepest existing directory in it is resolved through symlinks (what
# realpath -m does), so /var/x and /private/var/x compare equal on macOS.
abspath() {
	local p=$1 rest part res="" head tail=""
	case "$p" in /*) ;; *) p="$PWD/$p" ;; esac
	rest="$p/"
	while [ -n "$rest" ]; do
		part=${rest%%/*}
		rest=${rest#*/}
		case "$part" in
		"" | .) ;;
		..) res=${res%/*} ;;
		*) res="$res/$part" ;;
		esac
	done
	head=$res
	while [ -n "$head" ] && [ ! -d "$head" ]; do
		tail="/${head##*/}$tail"
		head=${head%/*}
	done
	[ -z "$head" ] && head=/
	head=$(CDPATH='' cd -P "$head" 2>/dev/null && pwd -P) || head=${head%/}
	[ "$head" = / ] && head=""
	res="$head$tail"
	printf '%s\n' "${res:-/}"
}

# now_ms: milliseconds since the epoch. BSD date has no %N, so fall back to
# perl (stock on macOS and Linux), then python3.
now_ms() {
	local n
	n=$(date +%s%N 2>/dev/null || true)
	case "$n" in
	*[!0-9]* | "")
		if command -v perl >/dev/null 2>&1; then
			perl -MTime::HiRes=time -e 'printf "%d\n", time() * 1000'
		else
			python3 -I -c 'import time; print(int(time.time() * 1000))'
		fi
		;;
	*) echo $((n / 1000000)) ;;
	esac
}

# mcp_start <stderr file> <timeout seconds> <command...>: run an MCP server
# on two named pipes, write end on fd 3 and read end on fd 4. A watchdog
# kills it after the timeout, standing in for timeout(1).
mcp_start() {
	local err=$1 secs=$2
	shift 2
	MCP_DIR=$(mktemp -d "${TMPDIR:-/tmp}/coal-mcp.XXXXXX") || return 1
	trap mcp_stop EXIT INT
	mkfifo "$MCP_DIR/in" "$MCP_DIR/out" || return 1
	"$@" <"$MCP_DIR/in" >"$MCP_DIR/out" 2>>"$err" &
	MCP_PID=$!
	exec 3>"$MCP_DIR/in" 4<"$MCP_DIR/out"
	(
		sleep "$secs"
		kill "$MCP_PID"
	) >/dev/null 2>&1 &
	MCP_WD=$!
}

# mcp_stop: close stdin so the server exits, reap it, clean up. Safe to call
# twice, and it removes the EXIT/INT trap mcp_start set.
mcp_stop() {
	trap - EXIT INT
	[ -n "${MCP_DIR:-}" ] || return 0
	exec 3>&- 4<&- 2>/dev/null || true
	[ -n "${MCP_WD:-}" ] && kill "$MCP_WD" 2>/dev/null
	[ -n "${MCP_PID:-}" ] && { wait "$MCP_PID" 2>/dev/null || true; }
	rm -rf "$MCP_DIR"
	MCP_DIR="" MCP_PID="" MCP_WD=""
	return 0
}
