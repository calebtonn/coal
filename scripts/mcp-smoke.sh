#!/usr/bin/env bash
# Pipe initialize, tools/list and a coal_find call into `coal mcp` over
# stdio against the sandbox data dir, print the responses, and fail if
# coal_find returns no result. Builds nothing; run `make build` first.
#
#   COAL_HOME  data dir, default .sandbox/coal; must be inside .sandbox/
#              unless COAL_ALLOW_OUTSIDE_SANDBOX=1
set -euo pipefail
. "$(dirname "$0")/sandbox-guard.sh"
cd "$repo"
export COAL_HOME="${COAL_HOME:-$sandbox/coal}"
in_sandbox_or_die COAL_HOME "$COAL_HOME"
bin=.sandbox/bin/coal
[ -x "$bin" ] || { echo "missing $bin; run make build" >&2; exit 1; }

mcp_start /dev/null 10 "$bin" mcp
trap 'mcp_stop' EXIT
trap 'mcp_stop; exit 130' INT
trap 'mcp_stop; exit 143' TERM
cat >&3 <<'JSON'
{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"mcp-smoke","version":"1"}}}
{"jsonrpc":"2.0","method":"notifications/initialized"}
{"jsonrpc":"2.0","id":2,"method":"tools/list"}
{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"coal_find","arguments":{"query":"budget"}}}
JSON
# Read until the coal_find response arrives, then close stdin so the
# server exits. The watchdog bounds a hung server; read -t (whole seconds,
# bash 3.2 ok) and a deadline keep the loop from hanging if the pipe stays open.
out=""
deadline=$((SECONDS + 10))
while [ "$SECONDS" -lt "$deadline" ] && IFS= read -t 10 -r line <&4; do
  out+="$line"$'\n'
  case "$line" in *'"id":3'*) break ;; esac
done
mcp_stop
printf '%s' "$out"

find_line=$(printf '%s' "$out" | grep '"id":3' || true)
if [ -z "$find_line" ] || printf '%s' "$find_line" | grep -q '"isError":true' || printf '%s' "$find_line" | grep -q '"results":\[\]'; then
  echo "mcp-smoke: coal_find returned no result" >&2
  exit 1
fi
echo "mcp-smoke: ok"
