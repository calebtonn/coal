# Changelog

## Unreleased

- #72: COAL no longer keeps copies of files from places that hold secrets, such as your Keychains, browser profiles, Mail, Messages, 1Password, Slack and Signal folders on a Mac, or its own data folder. A tool connected to COAL can attach a file by path only inside a folder where you already use COAL. Outside those folders the tool gets the same not-allowed message for every file, so it cannot learn whether a file exists or holds secrets. Inside them, a sensitive file is recorded as skipped, never stored. You can still attach any ordinary file yourself with `coal add --artifact` from a terminal.
- #70: a plain-language "What COAL does" section at the top of the README, a five-minute demo of capture, find, and resume in `docs/demo.md` (Phase 1 steps 1 to 4; the built UI stays outside the gate, and the checked run uses `DEMO_SKIP_UI=1`), a docs checklist and a user-impact line on the pull request template, and a line in `CLAUDE.md` that every PR updates the affected docs or says why none changed.
- #70, brought up to date with main (#68, #67, #69): the five-minute demo asks for Go 1.27, git, `jq`, `curl` and `python3`. The scripts run on stock macOS bash 3.2 and the BSD tools. Resume and `coal import claude-code` find the work when the project path goes through a symlink.
