# shellcheck shell=bash
# Sourced by sandbox-guard.sh. Portable helpers so the scripts run on stock
# macOS (bash 3.2, BSD userland) as well as Linux: no realpath -m, no
# coproc, no exec {fd}, no timeout, no date +%N.

# abspath <path>: absolute, normalized path; the path need not exist. The
# deepest existing directory in it is resolved through symlinks (what
# realpath -m does), so /var/x and /private/var/x compare equal on macOS.
abspath() {
	local p="$1" rest part res="" head tail=""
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

# mcp_alive_child <pid>: true if pid is still a child of this shell. Uses
# only `ps -o ppid= -p`, which stock Linux and BSD/macOS ps both accept.
# MCP_PARENT is the starting shell's pid ($$ is unchanged in subshells).
mcp_alive_child() {
	local pp
	pp=$(ps -o ppid= -p "$1" 2>/dev/null | tr -d ' ') || return 1
	[ -n "$pp" ] && [ "$pp" = "${MCP_PARENT:-}" ]
}

# mcp_start <stderr file> <timeout seconds> <command...>: run an MCP server
# on two named pipes, write end on fd 3 and read end on fd 4. A watchdog
# stops it after the timeout, standing in for timeout(1): TERM, then KILL,
# and only while the pid is still our child.
mcp_start() {
	local err="$1" secs="$2"
	shift 2
	MCP_DIR=$(mktemp -d "${TMPDIR:-/tmp}/coal-mcp.XXXXXX") || return 1
	MCP_PARENT=$$
	trap 'mcp_stop' EXIT
	trap 'mcp_stop; exit 130' INT
	trap 'mcp_stop; exit 143' TERM
	mkfifo "$MCP_DIR/in" "$MCP_DIR/out" || return 1
	"$@" <"$MCP_DIR/in" >"$MCP_DIR/out" 2>>"$err" &
	MCP_PID=$!
	exec 3>"$MCP_DIR/in" 4<"$MCP_DIR/out"
	(
		sleep "$secs"
		mcp_alive_child "$MCP_PID" || exit 0
		kill -TERM "$MCP_PID"
		sleep 2
		mcp_alive_child "$MCP_PID" && kill -KILL "$MCP_PID"
		exit 0
	) >/dev/null 2>&1 &
	MCP_WD=$!
}

# mcp_stop: close stdin so the server exits, reap it, clean up. Idempotent,
# and it clears the EXIT/INT/TERM traps mcp_start set so they do not fight
# a later trap in the caller.
mcp_stop() {
	trap - EXIT INT TERM
	[ -n "${MCP_DIR:-}" ] || return 0
	exec 3>&- 4<&- 2>/dev/null || true
	if [ -n "${MCP_WD:-}" ] && mcp_alive_child "$MCP_WD"; then
		kill -TERM "$MCP_WD" 2>/dev/null || true
	fi
	if [ -n "${MCP_PID:-}" ]; then
		if mcp_alive_child "$MCP_PID"; then
			kill -TERM "$MCP_PID" 2>/dev/null || true
			sleep 1
			mcp_alive_child "$MCP_PID" && kill -KILL "$MCP_PID" 2>/dev/null || true
		fi
		wait "$MCP_PID" 2>/dev/null || true
	fi
	if [ -n "${MCP_DIR:-}" ]; then
		rm -rf "$MCP_DIR"
	fi
	MCP_DIR="" MCP_PID="" MCP_WD="" MCP_PARENT=""
	return 0
}
