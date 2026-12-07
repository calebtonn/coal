# Changelog

All notable changes to COAL are recorded here. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions are the `v*` tags that trigger a release (ADR-021). There is no tagged release yet.

## [Unreleased]

### Added

- Install without Go (#47, ADR-021): `scripts/install.sh` downloads a release binary for macOS or Linux, amd64 or arm64, verifies its SHA-256 and installs it to `~/.local/bin`. A pushed `v*` tag builds the release with GoReleaser as a draft and attaches build provenance, which `gh attestation verify` can check.
- `coal init` prints the next steps: the `coal adapter install claude-code --settings` command and the exact MCP server JSON for the running binary.
- A clean-machine install test in CI (`.github/workflows/install-test.yml`) that removes Go, runs the installer and follows the README to a recorded manifest.
- `coal version` prints the release tag in a release build.

### Changed

- The README starts with the install command and a quickstart; building from source is a section for contributors.
- `coal adapter install` and `uninstall` recognize COAL's hooks by their command (`[ENV=v] <program named coal> hook <event>`, with the event of the hook group it sits in), not by a marker, because Claude Code strips unknown keys from hooks (anthropics/claude-code#88113). Hooks written by an older path of this binary, or by a coal that no longer exists, are replaced; a different coal that exists is kept and a warning says how to remove it. Hook commands end with `# coal-managed`, and handlers carry `"_coal": true`, as hints only (#61).
- Hook and MCP paths are no longer symlink-resolved; the `coal` on `PATH` is used when it is the running binary.
- `coal hook` ignores a trailing `#` comment in its arguments, so `# coal-managed` still works if the hook is not run through a shell.
- The install command is `curl --proto '=https' --tlsv1.2 -fsSL https://github.com/calebtonn/coal/releases/latest/download/install.sh | sh`. `install.sh` is a release asset, runs inside `main`, downloads over https only (plain http only to loopback, with a numeric port and no redirects), validates `COAL_VERSION`, and verifies build attestations with `gh` when it is logged in. The release workflow refuses a tag that is not on `main` and runs `make check` first.

### Fixed

- `coal adapter install` rejects a settings file with trailing data or a non-object value (including `null`) instead of dropping data or panicking (#61).
- `coal adapter install` no longer loosens file permissions: `settings.json.bak` keeps the mode of the file it copies, new files are 0600 and new directories 0700 (#53).
- `coal adapter install` follows a symlinked settings file instead of replacing the link, refuses a hook event value that is not an array instead of dropping it, keeps numbers as written, and syncs the file before the rename (#61).
