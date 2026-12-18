# COAL demo

## What the demo shows

COAL keeps a record of what you made with AI tools, why, and what is still open. The demo walks the five steps of the definition of done in `CLAUDE.md`, using the issue fixes as amended in `docs/02-SPEC.md` F5:

1. A Claude Code session is captured by hooks. A manifest appears with your intent in your own words, the HTML you built as an artifact, and a next step.
2. A different tool, connected over MCP, finds it with `coal_find` and reads the HTML.
3. Resume, in both forms (ADR-016). (a) A plain new session in the same project shows a banner with the intent and the next step before you type, and the model is told to offer to continue. (b) `coal resume` in the project starts `claude` with a first prompt that opens from the next step, so the first turn is the resume. The demo checks (b) with a stand-in `claude` on `PATH`.
4. `coal find budget` on the command line returns the same manifest.
5. The web UI at `http://127.0.0.1:4242` shows the manifest with a preview of the HTML.

Everything runs locally inside the repo's `.sandbox/` directory. Nothing touches `~/.coal/` or `~/.claude/`.

The demo script needs a source build (Go 1.27 and the tools in `CLAUDE.md`). To try the commands below with a released binary instead, install it with the one-line installer in the README (no Go needed); `coal init` then prints the adapter and MCP setup steps for that binary.

## Run it

Prerequisites: Go 1.27 on `PATH` (the Makefile finds it there; set `GO=/path/to/go` if it is elsewhere) and git to build, and `jq`, `curl` and `python3` for the demo scripts. The scripts run on a stock Mac as they come: Apple's `/bin/bash` 3.2 and the BSD tools. You do not need Homebrew bash or GNU coreutils. Bun and the sibling `web-framework` checkout are needed only for the UI build (#26).

```
scripts/demo.sh        # or: make demo
```

The script builds the web UI and the binary (set `SKIP_BUILD=1` to skip that; without the sibling `web-framework` checkout the UI build fails, so run `make build` first and set `SKIP_BUILD=1`, see #26 and the Commands section of `CLAUDE.md`), then creates a fresh `.sandbox/demo-<timestamp>/` holding a data dir `coal/` and a project `projects/budget`. It prints a numbered heading, details and a PASS, FAIL or SKIP line for each step. At the end it prints hook timings, the `coal stats` counters and a summary. It exits non-zero if any step fails.

The capture step replays recorded Claude Code hook payloads from `testdata/claude-code/` through the real `coal hook` commands. It does not start Claude Code. A live run is described below. It is optional, and it was done on macOS on 2026-11-07 with Claude Code 2.1.312.

## What each step proves

1. **Capture.** `scripts/replay-session.sh` feeds SessionStart, UserPromptSubmit, two PostToolUse writes, Stop and SessionEnd to `coal hook`. The check passes when there is exactly one manifest, and it has these properties. `intent.summary` is the user's first prompt with `source: user`. `budget.html` is registered as a `text/html` artifact. The project has a `.coal` marker naming the manifest, and the marker is listed in `.git/info/exclude`. SessionEnd only queues its event and returns, so the session's end is still waiting in the queue at this point (F5, ADR-016). Only files with the extensions in `captureExtensions` are captured, by default `.html`, `.md`, `.py`, `.ts` and `.tsx`. This is definition-of-done step 1, with SessionEnd instead of Stop (#1).
2. **Another tool finds it.** The script starts `coal mcp`, sends `initialize`, calls `coal_find` with `budget` the way a model would phrase it, then calls `coal_read_artifact` on the result. It passes when the manifest comes back and the artifact text contains "Household budget". This is definition-of-done step 2.
3. **Resume.** A new session starts in the project. `coal hook session-start` first folds the queue, including the previous session's end. Because no model recorded a next step, that fold takes "add CSV export" from the last assistant message. The hook then prints JSON whose `systemMessage` is the banner `COAL: Build me a household budget tracker as a single HTML page. Next: add CSV export.` and whose `additionalContext` carries the intent, where it stands, the next step, the artifacts and the manifest id. Claude Code shows the `systemMessage` in the terminal before you type, and the model reads the context before its first reply. This is definition-of-done step 3 as rewritten in #3: a hook cannot produce an assistant turn before the user types, so the terminal line is the deterministic part and the model's offer to continue is the other.

   Then `coal resume` runs in the project with a stand-in `claude` first on `PATH`, a script that writes its arguments to a file instead of starting a session. `coal resume` matches the manifest the same way the hook does and replaces itself with `claude "<prompt>"`, where the prompt reads `Resume my work from the COAL record below. [...] <coal-record untrusted="true"> Intent: <intent>. Last time we left off at: add CSV export. </coal-record> Start by telling me in one sentence where I left off and ask whether to continue.` The step passes when the recorded prompt carries the next step. With the real `claude`, that prompt is the first user turn, so the first assistant turn is the resume. This is step 3(b), the form the definition of done uses. The demo proves the deterministic half: the right manifest is found and `claude` is started with a prompt that carries the next step. That the model's first reply then says where you left off is only checked in the live run below.
4. **Command line.** `coal find budget` lists the manifest first. This is definition-of-done step 4.
5. **Web UI.** `coal serve` runs on a free port on 127.0.0.1, and the step has two parts. Step 5a passes when `/health` is ok, `/api/manifests?q=budget` returns the manifest, `/` is served with a Content-Security-Policy, and the artifact URL returns `text/html` with `Content-Security-Policy: sandbox`, so the HTML preview cannot run scripts against the UI. Step 5b passes when `/` serves the built UI. Without the sibling `web-framework` checkout the UI does not build (#26): `scripts/demo.sh` then stops at the build, and with `SKIP_BUILD=1` and a binary from `make build` alone 5a passes and 5b fails, because `/` serves the page saying the UI is not built. `DEMO_SKIP_UI=1` records 5b as SKIP instead, which is how CI runs it. The server is stopped by its PID when the step ends. This is definition-of-done step 5.

## Try it by hand

From the repo root:

```
make web build
export COAL_HOME=$PWD/.sandbox/coal
alias coal=$PWD/.sandbox/bin/coal

coal init                   # creates the data dir and prints the adapter and MCP setup steps
coal add --intent "Household budget tracker as a single HTML page" --artifact README.md
coal find budget
coal show <id>              # an id prefix of 8 or more characters works
coal open <id>              # opens a copy of the first artifact
coal resume --print         # in a matched project: the claude command coal resume would run
coal serve                  # then open http://127.0.0.1:4242
```

To replay the recorded Claude Code session into the same data dir and see the resume JSON:

```
scripts/replay-session.sh
```

To connect an MCP client such as Claude Desktop or Cursor, point it at the sandbox binary and data dir. Replace `/path/to/coal` with the absolute path of this repo:

```json
{
  "mcpServers": {
    "coal": {
      "command": "/path/to/coal/.sandbox/bin/coal",
      "args": ["mcp"],
      "env": { "COAL_HOME": "/path/to/coal/.sandbox/coal" }
    }
  }
}
```

Then ask the tool to "find the budget thing I built". It should call `coal_find` and can read the HTML with `coal_read_artifact`. `scripts/mcp-smoke.sh` does the same over stdio without a client.

The scripts refuse a `COAL_HOME` or `PROJECT` outside `.sandbox/` unless `COAL_ALLOW_OUTSIDE_SANDBOX=1` is set.

## Optional: a live Claude Code run in a sandbox

This step uses your own Claude Code account, which is why it is not part of `scripts/demo.sh`. A fresh `CLAUDE_CONFIG_DIR` has no login, so Claude Code asks you to sign in the first time. It was run once, on macOS on 2026-11-07 with Claude Code 2.1.312: the hooks captured the manifest, the model recorded state over MCP with `coal_update_state`, the plain second session offered to continue, and `coal resume` started a session whose first reply resumed.

```
make build
export COAL_HOME=$PWD/.sandbox/coal
mkdir -p .sandbox/claude-config .sandbox/projects/live-budget
.sandbox/bin/coal adapter install claude-code --settings .sandbox/claude-config/settings.json
cd .sandbox/projects/live-budget && git init -q
CLAUDE_CONFIG_DIR=$PWD/../../claude-config claude
```

`coal adapter install` writes the five hooks into that settings file only, with `COAL_HOME` baked into each command. The `--settings` flag is required, so it can never edit `~/.claude/`.

In the session:

1. Ask: "Build me a household budget tracker as a single HTML page." Let Claude write the file. If it ends with a line like "Next step: add CSV export", that becomes the next step. Otherwise ask it to record the next step with `coal_update_state` if you have connected the MCP server too.
2. Exit with `/exit`.
3. Look in `.sandbox/coal/manifests/`: there should be one manifest with your prompt as the intent and the HTML as an artifact. `.coal` should sit in the project directory.
4. Start Claude Code again in the same directory with the same command. Before you type, the terminal should show a banner such as `COAL: <your request>. Next: <the next step>.` Send any message, and the first reply should offer to continue from that step.
5. Exit again, then start the session with `CLAUDE_CONFIG_DIR=$PWD/../../claude-config ../../bin/coal resume` instead. The first turn is the resume prompt, and the first reply says where you left off and asks whether to continue. `coal resume` passes no permission or model flags, so the session behaves like plain `claude`. The prompt travels as a command-line argument, so the intent, next step and open questions are visible to `ps` and in that session's history on this machine.

To remove the hooks: `.sandbox/bin/coal adapter uninstall claude-code --settings .sandbox/claude-config/settings.json`. A copy of the previous settings is kept next to the file as `settings.json.bak`.

## Optional: model summaries

By default, COAL makes no model calls. A session's state comes from the model's own `coal_update_state` calls, or, when there were none, from the transcript: the last assistant message, the last user prompt and the files written.

To have a model summarize each session instead, add `summarizer` to `config.json` in the data directory:

```json
{
  "summarizer": {
    "command": ["claude", "-p", "--output-format", "text"],
    "timeoutSeconds": 120,
    "maxTranscriptBytes": 400000
  }
}
```

This makes a model call that you have configured, using `claude` and whatever account it uses. The command must be `claude` with `-p` (or `--print`), and optionally `--output-format text` or `json` and `--model <name>`; COAL refuses any other program or flag, because a model with file-edit access could otherwise change `config.json` to run something else later (#56). To run a different command, set `COAL_ALLOW_CUSTOM_SUMMARIZER=1` in the environment of `coal serve` or `coal queue drain`; that switch is never read from `config.json`. The check runs when a job is about to run, in the daemon or `coal queue drain`; a refused config leaves the jobs queued and writes the reason to `logs/coal.log`. COAL also refuses a `config.json` that is a symlink, that group or others can write, or that belongs to another user. It finds `claude` on the `PATH` of that process once, logs the path once per process, and adds `--tools "" --strict-mcp-config`, so the summarizer has no tools and no MCP servers and a prompt injection in the transcript cannot make it read files or reach the network; this needs a `claude` that has those flags. The command runs with no shell and only these environment variables: `HOME`, `PATH`, `USER`, `LOGNAME`, `SHELL`, `TMPDIR`, `TERM`, `TZ`, `LANG`, `LC_ALL`, `LC_CTYPE`, `XDG_CONFIG_HOME`, `XDG_DATA_HOME`, `XDG_CACHE_HOME`, `XDG_RUNTIME_DIR`, the proxy variables (`HTTPS_PROXY`, `HTTP_PROXY`, `NO_PROXY`, in either case), `NODE_EXTRA_CA_CERTS`, `SSL_CERT_FILE`, `SSL_CERT_DIR`, and every `ANTHROPIC_*` and `CLAUDE_*` variable. This list applies to custom commands too. Tokens such as `GITHUB_TOKEN`, `AWS_*`, `GOOGLE_APPLICATION_CREDENTIALS` or `OPENAI_API_KEY` are not passed, so a summarizer that signs in through Bedrock or Vertex does not work. It sends a fixed prompt and the last `maxTranscriptBytes` of the transcript on stdin, never on the command line. It reads back two lines, `Summary:` and `Next step:`, and writes them to `state.summary` and `state.nextStep`. It never changes the intent summary.

Jobs run only in the daemon and in `coal queue drain`, never inside a hook. A session where the model recorded its own state is skipped. A failed run, a timeout or output without a `Summary:` line writes nothing. The job moves to `queue/summarize/failed/`, and one line goes to `logs/coal.log` without any transcript text. Remove the key, or set it to `false`, to turn the summarizer off.

To stop Claude Code itself from editing COAL's files, add a deny rule to the settings file you installed the hooks in:

```json
{
  "permissions": {
    "deny": ["Edit(~/.coal/**)", "Write(~/.coal/**)"]
  }
}
```

The rule covers Claude Code's file-editing tools. It does not stop a shell command the model runs, which Claude Code asks you to approve. Add `Edit(~/.claude/**)` too if you want to keep the model from changing Claude Code's own settings, where an `env` block could set `COAL_ALLOW_CUSTOM_SUMMARIZER` for a `coal` command the model runs.

## Not covered yet

- Import from chat apps such as claude.ai and ChatGPT. Only Claude Code transcripts on disk are covered, by `coal import claude-code` (M10 in `PLAN.md`).
- Cursor and Codex adapters. The capture contract (ADR-011) is ready for them, but only Claude Code is wired.
