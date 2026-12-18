<p align="center">
  <img src="assets/icon-256.png" alt="COAL icon: a lump of coal cracked open with a diamond inside" width="160">
</p>

<h1 align="center">COAL</h1>
<p align="center"><b>Cognitive Orchestration AI Layer</b></p>
<p align="center">A record of your work that you own and any AI tool can read.</p>
<p align="center"><a href="https://coalmine.io">coalmine.io</a></p>
<p align="center">
  <a href="https://github.com/calebtonn/coal/stargazers"><img alt="GitHub stars" src="https://img.shields.io/github/stars/calebtonn/coal?style=flat&color=1d6b65"></a>
  <a href="LICENSE"><img alt="License: Apache 2.0" src="https://img.shields.io/badge/license-Apache%202.0-1b2333"></a>
  <img alt="Status: pre-alpha" src="https://img.shields.io/badge/status-pre--alpha-e8a63c">
</p>

## What COAL does

You use AI tools to make things, such as a page, a script, or a plan. COAL saves those work sessions for you automatically, on your own computer, while you work. Later you look up something you made, such as a budget page, and you get that work back. When you return to the same project, you see the next step before you start, so you pick up where you left off.

COAL is a developer tool today, and a consumer version is the goal.

The five-minute walkthrough is in [docs/demo.md](docs/demo.md).

I use Claude, ChatGPT, Cursor and Claude Code in the same week. Each one produces things: an HTML page, a script, a plan, a decision. Each one forgets what I was doing when the session ends. Last week I spent twenty minutes scrolling through chats looking for a budget tracker I had built, because the only way to find it was to remember which conversation it was in.

COAL keeps a record of that work outside any one tool. For each thing you were working on it stores:

- the intent, in your own words
- the artifacts, content-addressed, with which tool and model produced them
- the state: last activity, next step, open questions

It runs on your machine. The record is a folder of JSON files you can read with any editor. Any tool that speaks MCP can search it and write to it. Start a new session in a folder that has a record and the next step is on screen before you type. Start it with `coal resume` and the first thing the tool says is where you left off.

## Install

This puts `coal`, the one program COAL is, on your computer. The five-minute walkthrough in [docs/demo.md](docs/demo.md) builds it from source instead; you can use the `coal` you install here for it too, once there is a tagged release.

You do not need Go, Homebrew or an account. You do need to be comfortable typing commands in a terminal: on a Mac, open the Terminal app (press Command-Space, type Terminal); on Linux, open any terminal. Paste this line and press Return:

```
curl --proto '=https' --tlsv1.2 -fsSL https://github.com/calebtonn/coal/releases/latest/download/install.sh | sh
```

It works on macOS and Linux, on Intel and ARM chips. It downloads one file, `coal`, from this project's GitHub releases, checks that the download is intact (a SHA-256 checksum, which catches a corrupt download but not a tampered release; see `gh attestation verify` below), and puts it in `~/.local/bin` inside your home folder. It does not use `sudo` and changes nothing else on your machine.

**What you will see.** Lines like these, ending in a short "Next" hint:

```
Installing coal for darwin/arm64
Checksum OK (coal_0.1.0_darwin_arm64.tar.gz)
Installed coal 0.1.0 (go1.27.3) to /Users/you/.local/bin/coal
```

If it says `~/.local/bin is not on your PATH`, copy the `export PATH=...` line it prints into `~/.zshrc` (Mac) or `~/.bashrc` (Linux), then open a new terminal window. Until you do, type the full path it shows instead of `coal`.

**How you know it worked.** Run `coal version`. It prints `coal 0.1.0` followed by a Go version in brackets. If it prints that, you are done with the install. If the installer says `checksum mismatch`, it installed nothing; run the command again, and [open an issue](https://github.com/calebtonn/coal/issues) if it repeats.

**Options.** `COAL_VERSION=v0.1.0` installs a specific release, `COAL_INSTALL_DIR=/some/folder` changes where it goes (put them before `sh`, as in `curl ... | COAL_VERSION=v0.1.0 sh`). Each release also carries a build attestation, which is the check against a tampered release: if you have the GitHub CLI (`gh`) logged in, the installer runs `gh attestation verify` itself and stops if it fails, and otherwise prints "Provenance not verified". You can run it yourself on any download: `gh attestation verify <file> --repo calebtonn/coal`. The decision behind all this is ADR-021.

**Upgrade, uninstall, and your data.** To upgrade, run the install command again. To uninstall, run `coal adapter uninstall claude-code --settings ~/.claude/settings.json`, remove the `coal` entry from your MCP config, then delete `~/.local/bin/coal`. Neither the installer nor the uninstall ever deletes `~/.coal`, where your record lives. If `coal adapter install` warns that your settings have hooks from another `coal`, it left them alone; the warning says how to remove them.

**Downloading from the releases page in a browser** works, but macOS will refuse to open the unsigned binary ("cannot be verified"). Run `xattr -d com.apple.quarantine coal` on it, or allow it in System Settings, Privacy & Security. The `curl` command above does not hit this. COAL is not yet signed or notarized by Apple.

**Still developer-only today.** The install itself is one command, but using COAL afterwards is not yet for everyone. What is missing:

- It runs in a terminal. There is no app, no `.pkg` installer and no window to click; the web page at `http://127.0.0.1:4242` is a placeholder in releases.
- Capturing your Claude Code sessions means running a command that edits Claude Code's `settings.json`, and connecting Claude Desktop or Cursor means pasting JSON into their config file (`coal init` prints it for you).
- Homebrew is not offered yet. Windows has no build.
- There is no tagged release yet, so the install command fails with an error about the latest release until the first one is published. Until then, build from source (below).

## Quickstart: your first recorded manifest

```
coal init
```

`coal init` creates `~/.coal` and prints the steps below with your binary's path filled in, including the MCP JSON.

1. **Record what Claude Code builds.** Add the COAL hooks to its settings file. `--settings` is required, because COAL never edits `~/.claude/` on its own; the old file is kept as `settings.json.bak`:

   ```
   coal adapter install claude-code --settings ~/.claude/settings.json
   ```

2. **Let AI tools search the record.** Add the server to the MCP config of Claude Desktop, Cursor or Claude Code. `coal init` prints this with the absolute path of the binary:

   ```json
   {
     "mcpServers": {
       "coal": { "command": "/home/you/.local/bin/coal", "args": ["mcp"] }
     }
   }
   ```

   - Claude Desktop (macOS): `~/Library/Application Support/Claude/claude_desktop_config.json`
   - Cursor: `~/.cursor/mcp.json` for all projects, or `.cursor/mcp.json` in one project
   - Claude Code: run `claude mcp add coal -- /home/you/.local/bin/coal mcp`. If you use a custom data directory, add `-e COAL_HOME=<dir>` before `coal`.

   Restart the client after you edit its config.

3. **Record something.** Run Claude Code in a project directory and ask it to build something; the hooks queue each file it writes (every project file except junk and build folders, lockfiles, binaries, and secret or credential files; to capture only certain types, set `captureExtensions` in `config.json`), and the daemon (`coal serve`) or `coal queue drain` folds the queue into a manifest. To record one without Claude Code, run this inside a project directory (not your home directory):

   ```
   coal new --intent "build a budget tracker"
   ```

4. **See it.**

   ```
   coal find                 # lists manifests, newest first
   coal find budget          # searches
   coal validate ~/.coal/manifests/*.json
   ```

`.github/workflows/install-test.yml` runs this path on Ubuntu and macOS with Go removed, and reports how long it took; `scripts/install-smoke.sh` is the same thing for a local run. Pre-alpha: run a real session, then `coal resume` in that directory, and see [`docs/poc/DEMO.md`](docs/poc/DEMO.md) for the full demo.

## Status

Pre-alpha, and being built in the open. The release and installer above are in the repo and tested in CI, and there is no tagged release yet. `main` holds the spec, the decisions behind it, the task list (`docs/05-MVP-TASKS.md`) and the Phase 1 implementation in Go. The code began as Dave Nicoll's proof of concept on the `poc/go` branch; ADR-018 adopted it as the implementation, and it has been on `main` since 2026-11-07. It runs the demo from a recorded Claude Code session: capture through the hooks, find over MCP and from the CLI, the resume line at session start, and `coal resume`. It was run once against a live Claude Code session on macOS on 2026-11-07: the hooks captured a manifest, the model recorded state over MCP, a plain new session offered to continue, and `coal resume` resumed. That run found nine bugs, #20 to #28. #20, #22, #23, #24 and #25 are fixed, and a tenth, #31, was found on 2026-11-08 after that run and is also fixed. Those three Phase 1 gate bugs, #21, #27 and #28, are now fixed, and no Go test package fails on macOS any more. #26, the unpublished web UI framework, is still open but is not a Phase 1 gate item (ADR-020). The web UI depends on a package that is not published, so `make web` works only with the sibling checkout; without it the binary still builds and serves a placeholder page at `/`, and a release ships that page. [`docs/02-SPEC.md`](docs/02-SPEC.md) is the spec, [`docs/06-DECISIONS.md`](docs/06-DECISIONS.md) holds the decisions, and [`docs/poc/STATUS.md`](docs/poc/STATUS.md) is the build log. If you want to follow along or help, read the spec, look through the code, and open an issue where something is wrong or unclear. [CONTRIBUTING.md](CONTRIBUTING.md) has the rest.

## Build from source

For contributors. You need Go 1.27 and git. The demo scripts also need `jq`, `curl` and `python3`; they run under the stock macOS bash 3.2 and BSD tools, so nothing needs installing through Homebrew for them. The Makefile finds Go on `PATH`; pass `GO=/path/to/go` if it is elsewhere.

```
make build                              # builds .sandbox/bin/coal
make test                               # every package passes on macOS too
SKIP_BUILD=1 make demo                   # the five definition-of-done steps in a fresh .sandbox/demo-*/
SKIP_BUILD=1 DEMO_SKIP_UI=1 make demo   # the same, with the built-UI check (5b) recorded as SKIP (#26)
make check                              # gofmt, vet, the drift tests and the site build; run it before a PR
```

Run the binary with `COAL_HOME` set, or pass `--home`:

```
export COAL_HOME=$PWD/.sandbox/coal
.sandbox/bin/coal init
.sandbox/bin/coal version               # coal 0.1.0-poc and the Go version; a release prints its tag
.sandbox/bin/coal find budget
```

The web UI does not build from a fresh clone. `make web`, `make e2e` and the demo's step 5b need Bun and `../web-framework`, a checkout of `@davenicoll/web-framework` next to this repo, and that package is not published (#26). Without it, run the demo as `SKIP_BUILD=1 make demo` after `make build`: steps 1 to 5a pass, step 5b (the built-UI check) fails, and `http://127.0.0.1:4242` serves a page saying the UI is not built. `DEMO_SKIP_UI=1` records 5b as SKIP instead, which is how CI runs it.

## Layout

```
coal/
  .claude/skills/               Repo skills for Claude Code: drift-review
  .github/                      CI and site deploy workflows, the pull request template
  CLAUDE.md                     Instructions for Claude Code
  CONTRIBUTING.md               How to help now
  .goreleaser.yaml              Release build: darwin and linux, amd64 and arm64
  Makefile                      Build, test and demo targets
  go.mod                        The one Go module
  assets/                       Icon: icon.png plus 16 to 512 px sizes
  cmd/coal/                     The one binary: CLI, daemon, MCP server, hooks
  docs/
    01-THESIS.md                Why this exists, one page
    02-SPEC.md                  MVP functional spec
    03-ARCHITECTURE.md          Components, data flow, diagrams
    04-INTENT-MANIFEST.md       The open standard (v0.1)
    05-MVP-TASKS.md             Ordered build tasks with acceptance criteria
    06-DECISIONS.md             Architecture decision records
    07-DRIFT.md                 Sources of truth in order, make check, the drift review, changing the vision
    demo.md                     Five-minute walkthrough: save a session, find it, pick up where you left off
    drift/                      Drift review reports
    poc/                        PLAN, STATUS and DEMO for the implementation
  internal/                     The library: app, capture, daemon, drift, fold, importer, index,
                                manifest, marker, mcpserver, metrics, paths, queue, secrets, store, summarize
  spec/
    intent-manifest.schema.json JSON Schema for the manifest, embedded in the binary
    examples/                   Example manifests
  web/                          Web UI: Svelte 5, built with Bun, embedded in the binary
  scripts/                      Installer, install smoke test, demo, session replay, MCP smoke test, sandbox guard
  site/                         coalmine.io: the one-page site and the script that publishes it with the schema from spec/
  testdata/claude-code/         Recorded hook payloads and transcripts
```

One binary. `coal` is the whole thing: CLI, daemon, MCP server and hooks, built from `cmd/coal`. The library lives under `internal/`. I will split a package out only if someone else needs one piece on its own.

## What the MVP covers

Capture comes from Claude Code only. Cursor, Codex CLI and Gemini CLI have lifecycle hooks too, but one adapter is enough to test whether the record is worth keeping (ADR-011). The case that started this (a page buried in a claude.ai chat) is handled in the MVP by running `coal add` on a downloaded file. Browser capture comes in Phase 2. The MVP shows that the record and the resume work with one harness. It does not yet show that capture works everywhere.

## Phases

The MVP is Phase 1. Phases 2 through 5 describe where this goes if Phase 1 holds up. Each one starts only after the retro on the one before it. Phase 5 is a proposal (ADR-017), and a small part of it may land earlier. Phase 1 has a date. The others do not.

| Phase | Name | Status | What it has to show |
|---|---|---|---|
| 1 | Record | MVP, in progress | A record captured in one tool can be read back and resumed in another, with sessions attached to the right intent |
| 2 | Reach | Not started | Capture works from every coding agent with hooks and from chat apps, which have none |
| 3 | Attention | Not started | The record plus simple rules is enough to surface the right thing at the right time |
| 4 | Portability | Not started | Someone else's software writes manifests that work here |
| 5 | Places | Proposed | An area of work opens from one place, with its tools and next step |

### Phase 1: Record (the MVP, six weeks)

- Intent Manifest v0.1, with a published schema, an example and a validator
- Claude Code hooks: capture on write, queue the summary at session end
- Resume: the next step on screen before you type; `coal resume` opens the session from it
- History: `~/.coal/` is a git repo, committed by the daemon
- MCP server and `coal` CLI. The local web UI is Phase 2, not a Phase 1 gate item (ADR-020, #26, #46)
- One binary, `coal`, with the library under `internal/`

Done when: the week six retro. If I have not reached for it unprompted at least five times in a week, I stop.

### Phase 2: Reach

- Local web UI completion, including a published or replaced framework (ADR-020, #26, #46). The UI Specialist is a Phase 2 hire
- Cursor and Codex adapters on the Phase 1 capture contract
- `coal import` (ADR-012): build manifests from session logs already on disk and from claude.ai and ChatGPT exports (a first version, `coal import claude-code`, already exists)
- Browser capture from claude.ai and chatgpt.com, if import is not enough
- Code provenance by reference to Agent Trace (ADR-015)
- Semantic search with a local embedding model
- Raycast extension as the entry point

Done when: a manifest written by something other than Claude Code is found and resumed from a third tool.

### Phase 3: Attention

- Signals: calendar, git activity, IDE focus, time of day
- Surfacing by context instead of search
- Policy engine: editable rules; the user's overrides are the training signal
- Interrupt gating for Slack and chat
- Menu bar app for notifications and launching

Done when: surfaced items get opened more often than dismissed, and nobody has turned surfacing off.

### Phase 4: Portability

- Spec v1.0 with a second implementer
- Encrypted multi-device sync
- Export and import between stores
- Optional adapter for a preferences store such as OpenMemory
- Org install and fleet config, open source like everything else

Done when: a manifest written by software this repo did not produce validates and resumes here.

### Phase 5: Places (proposed, ADR-017)

- A name and an icon for each area of work, such as the home budget or a video
- Areas that stay open, with projects inside them through `partOf`
- A kit of entry points: chats, MCP servers, and links to docs, data, planners, notes, and files that open in apps outside AI, such as a Final Cut Pro library
- Large files, such as video exports, kept by reference instead of copied (the schema change lands by spec v1.0)
- Opt-in folder watching, so work in apps without hooks still updates the record
- `coal open` and launchers that bring up the kit, the active projects and the next step together
- MCP servers attached on open where the tool allows it, and listed as links where it does not

Done when: at the retro after a month of use, most work on the home budget and one other area started from their place, and nothing in their kits had to be set up again by hand.

## Principles

- Local first. Your data lives in `~/.coal/`. There is no account.
- Files are the truth. Manifests are plain JSON. SQLite is an index that can be deleted and rebuilt.
- The schema is the product. The daemon is one implementation of it.
- Rules about attention, interruption and routing belong to the user and are readable by the user.

## Secrets

COAL keeps a record of what you made, and people paste keys into prompts. So before COAL stores any text you or a model wrote, it looks for known credential shapes, such as API keys, tokens, private keys and `password=...` lines, and replaces each one with `[redacted: <kind>]`. Files that look like they hold a secret are not copied into `~/.coal/artifacts/`. This is pattern matching: a secret with no recognizable shape, or one inside a longer passphrase, can get through, and history written before this behavior stays in the data directory's `.git` until you scrub it. `coal purge <hash>` removes a stored file that holds a secret. The details, the limits and the scrub recipe are in [docs/04-INTENT-MANIFEST.md](docs/04-INTENT-MANIFEST.md#secrets-and-redaction).

## License

Apache 2.0. See [LICENSE](LICENSE). All of it is open source: the schema, the library, the CLI, every adapter, and the policy engine when it exists. No paid tier.
