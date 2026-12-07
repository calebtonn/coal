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
- `coal adapter install` marks the hooks it writes with `"_coal": true` and edits only those. A hook from another program that happens to be named `coal` is left alone (#61).

### Fixed

- `coal adapter install` no longer loosens file permissions: `settings.json.bak` keeps the mode of the file it copies, new files are 0600 and new directories 0700 (#53).
- `coal adapter install` follows a symlinked settings file instead of replacing the link, refuses a hook event value that is not an array instead of dropping it, keeps numbers as written, and syncs the file before the rename (#61).
