# Intent Manifest Specification v0.1

Status: Draft. Version 0.1 freezes at the Phase 1 retro (T14); until then additive changes land in 0.1 (ADR-019). The schema file is `spec/intent-manifest.schema.json`. Examples are in `spec/examples/`.

## Purpose

An Intent Manifest is a portable, user-owned record of one unit of intent: what a person is trying to accomplish, what has been produced toward it, and where it stands. Any AI tool may read or write manifests on behalf of the user. The user may read, edit, move, or delete them with any text editor.

## Design rules

1. **Plain JSON.** No binary, no custom encoding. One manifest per file.
2. **User's words first.** `intent.summary` should be the user's phrasing when available, not a model's paraphrase.
3. **Artifacts with a uri are identified by (manifest, uri) and keep their history in versions[].** Artifacts without a uri are identified by content hash. The top-level hash always points at the latest version.
4. **Provenance is mandatory.** Every manifest records which tool wrote it. A user can always answer "where did this come from."
5. **Additive evolution.** New versions add optional fields. Readers must ignore unknown fields.
6. **No secrets.** Manifests must not contain credentials, tokens, or session cookies. `sessionRef` is an opaque locator, never an auth token. Free text a person or a model writes is redacted before it is stored (see "Secrets and redaction" below). If a secret reaches an artifact body anyway, `coal purge <hash>` deletes the body, marks every version that used it `skipped: "purged"` and replaces the version's `hash` with the salted blind hash of the body; this is the one exception to never deleting user data. The data directory's `.git` history still holds older manifests, and purge does not rewrite history.

## Fields

### Top level

| Field | Type | Required | Description |
|---|---|---|---|
| `$schema` | string | yes | `https://coalmine.io/schema/intent-manifest/0.1.json` |
| `version` | string | yes | `"0.1"` |
| `id` | string (UUIDv7) | yes | Stable identity |
| `rev` | integer (1 or more) | no | Write revision. Incremented on every write. A writer passes back the `rev` it read and gets a conflict if it moved. |
| `intent` | Intent | yes | |
| `status` | enum | yes | `active` \| `paused` \| `done` \| `abandoned` |
| `artifacts` | Artifact[] | yes (may be empty) | |
| `state` | State | yes | |
| `provenance` | Provenance | yes | Who created this manifest |
| `links` | Link[] | no | Relations to other manifests |
| `contexts` | Context[] | no | Where this intent is relevant; drives surfacing without search |
| `owner` | Owner | no | For future multi-user and sync |
| `privacy` | Privacy | no | Defaults to `{ "scope": "local" }` |
| `createdAt` | ISO 8601 UTC | yes | |
| `updatedAt` | ISO 8601 UTC | yes | |
| `ext` | object | no | Namespaced extensions, e.g. `ext["com.example.tool"]` |

### Intent

| Field | Type | Required | Description |
|---|---|---|---|
| `summary` | string (1 to 200 chars) | yes | One line |
| `goal` | string | no | Longer statement; a model may write this |
| `source` | enum | no | `user` \| `model`. Who wrote `summary`. Readers should prefer `user`. Defaults to `model` when absent. |
| `tags` | string[] | no | Free-form |

### Artifact

| Field | Type | Required | Description |
|---|---|---|---|
| `hash` | string | yes | `sha256:<hex>` of the latest version. When `skipped` is set at registration, the value is a salted HMAC-SHA256 blind hash, not the digest of a body. `coal purge` replaces the hash of a purged version with the same kind of blind hash, computed over the body before it is deleted, so no plain SHA-256 of the secret stays in the manifest. |
| `title` | string | yes | Human name |
| `type` | enum | yes | `html` \| `code` \| `doc` \| `data` \| `image` \| `other` |
| `mime` | string | yes | e.g. `text/html`. When the caller gives none, COAL sets it from its own table for the extensions it classifies, so the same file gets the same MIME on every machine; other extensions use the host's table, then a check for text. |
| `uri` | string | no | Original location (`file://`, `https://`). When present, the manifest and `uri` together identify the artifact, and `versions` holds its history. |
| `size` | integer | no | Bytes of the latest version |
| `createdAt` | ISO 8601 | yes | When the latest version was recorded |
| `producer` | Provenance | yes | Which tool produced the latest version (may differ from manifest provenance) |
| `versions` | ArtifactVersion[] | no | Every recorded body, oldest first. At least one entry when present. The last entry matches the top-level `hash`, `size`, `createdAt` and `producer`. |
| `skipped` | string | no | Why the latest body was not copied, for example a possible secret. Bodies over 5 MiB are recorded as skipped `"too large"` with no `size`. |
| `ext` | object | no | Namespaced extensions for this artifact, e.g. `ext["dev.agent-trace"]` |

Simple readers can ignore `versions` and use the top-level fields, which always describe the latest version.

What COAL will read when it registers a file by path:

- It never reads the COAL data directory (`config.json`, which holds the salt for blind hashes, the manifests, the queue, the logs and the stored bodies), nor a credentials directory such as `~/.ssh`, `~/.aws`, `~/.gnupg`, `~/.claude`, browser profiles, the macOS `~/Library` Keychains, Cookies, Safari, Mail and Messages directories, `/etc`, `/proc` or `/sys`. These are matched without regard to case and after symlinks are resolved. A path spelled inside one of them is refused before the file system is touched, a path that reaches one through a symlink is refused once it is resolved, and the artifact is recorded with `skipped` set to `sensitive location: ...` and a blind hash of the path, never of the body.
- Also never read: the 1Password, Arc, Vivaldi, Opera, Slack, Signal and Discord folders under `~/Library/Application Support`, `~/Library/Containers`, `~/Library/Group Containers`, `~/Library/Accounts`, `~/.config/op`, `~/.config/gcloud` and `~/.azure`. On macOS `/System/Volumes/Data/Users/you` is the same place as `/Users/you`, so that prefix is ignored before matching.
- A path registered through MCP (`coal_register_artifact`) or the daemon API (`POST /api/manifests/:id/artifacts`) is accepted only inside a folder where COAL already has its own `.coal` marker. The marker must be a regular file owned by you (not a link, and not hard-linked to another name), in a folder that is not your home, `/`, a parent of your home or the COAL data folder, and it must name a record that exists in your COAL store and has a path context in that folder, the kind `coal new`, the hooks or the importer write. A `path` context recorded by a tool does not count, because any connected tool can record one, and a `.coal` file that came with a download or a cloned repo does not count, even if it names a real record whose project is somewhere else. The file must lie under that folder after symlinks are resolved, so a link inside the folder that points out is refused, with the same error whether or not the target exists. The folder check runs before the sensitive-location check, so a refused path does not reveal whether the file exists or is sensitive. A tool connected to COAL can still read non-sensitive files inside folders where you use COAL, meaning folders whose `.coal` marker names a record that has a path context in that folder, and nowhere else; credentials, browser data, mail and COAL's own data are never read. The formal record of this rule will be in the threat-model ADR (ADR-022, in progress); this page is the product-facing statement until then.
- Tools connected to COAL can't read sensitive files. Outside your COAL project folders they get a not-allowed error. Inside them the file is recorded as skipped, never stored. The error is the same whether the outside file exists or not, and whether it is sensitive or not, so it does not reveal either.
- What you see when a path is refused: over MCP or the API the error reads `path <path> is not inside a folder where COAL is in use; send the content inline, or ask the user to run coal add --artifact from a terminal` (HTTP 400). A sensitive path inside a marked folder is not an error but a skipped record (outside one, it gets the confinement error above): the MCP result says `The content was not stored: sensitive location: <where>.` and `coal add --artifact` prints `<path>: body not copied (sensitive location: ...)`. A path that does not exist, or is not a regular file, inside a marked folder is a plain error as well.
- A file with more than one hard link is never copied, because a link inside a project can be a second name for a credentials file or for COAL's own data. It is recorded with `skipped` set to `hard-linked file` and a blind hash of the path. This applies on every route, `coal add` included; copy the file and register the copy if you need it.
- The override is to register the file yourself: `coal add --artifact <path>` from a terminal is not limited to marked folders, because the person at the keyboard chose the file; it still refuses the locations above. Inline `content` needs no path and is always accepted over MCP and the API.
- The file is opened once, without following a final symlink, and read from that open file, so swapping the file for a link after the checks does not change what is read. On Linux the name of the open file is checked again, which also catches a parent directory swapped for a link; macOS has no such check without extra system bindings, so there only the final file is protected. If the opened file is not the one that was checked, the artifact is recorded as skipped (`sensitive location: changed while reading`).

When an [Agent Trace](https://agent-trace.dev/) record exists for a code artifact, the artifact references it under `ext["dev.agent-trace"]` as `{"uri": "...", "hash": "sha256:..."}`. Either field may be left out. COAL does not add line-level attribution itself: Agent Trace records which lines came from which conversation, and COAL records the intent and state around them (ADR-015).

### ArtifactVersion

| Field | Type | Required | Description |
|---|---|---|---|
| `hash` | string | yes | `sha256:<hex>`. When `skipped` is set at registration, the value is a salted HMAC-SHA256 blind hash, not the digest of a body. `coal purge` replaces the hash of a purged version with the same kind of blind hash, computed over the body before it is deleted. |
| `size` | integer | no | Bytes |
| `createdAt` | ISO 8601 | yes | When this version was recorded |
| `producer` | Provenance | yes | Which tool produced this version |
| `skipped` | string | no | Why this body was not copied |

### State

| Field | Type | Required | Description |
|---|---|---|---|
| `lastActivityAt` | ISO 8601 | yes | |
| `nextStep` | string | no | What the user or tool said comes next |
| `openQuestions` | string[] | no | Unresolved items |
| `summary` | string | no | Short narrative of where things stand |

### Provenance

| Field | Type | Required | Description |
|---|---|---|---|
| `tool` | string | yes | e.g. `claude-code`, `claude.ai`, `cursor`, `coal-cli`, `human` |
| `model` | string | no | e.g. `claude-opus-5-5` |
| `sessionRef` | string | no | Opaque locator the tool can use to reopen the session. The schema rejects values that start like common tokens (`Bearer `, `sk-`, `xoxb-`, `ghp_`, `github_pat_`, `AKIA`). |
| `capturedBy` | string | no | The adapter that wrote the record, e.g. `coal-adapter-claude-code@0.1.0` |

### Link

| Field | Type | Required | Description |
|---|---|---|---|
| `rel` | enum | yes | `related` \| `supersedes` \| `supersededBy` \| `derivedFrom` \| `partOf` |
| `id` | string (UUIDv7) | yes | Target manifest |

### Context

A context is a place or moment where this intent is relevant. When a tool reports it is in a matching context (the working directory is under `key`, the calendar event is starting, the channel is open), the manifest is surfaced without a search. This is the hook anticipation hangs on.

| Field | Type | Required | Description |
|---|---|---|---|
| `kind` | enum | yes | `repo` \| `path` \| `url` \| `calendar` \| `channel` \| `project` \| `other` |
| `key` | string | yes | A stable identifier: repo remote URL, absolute path, calendar event id, channel id |
| `label` | string | no | Human name for display |

### Owner

| Field | Type | Required | Description |
|---|---|---|---|
| `id` | string | yes | Local id or DID in future versions |

### Privacy

| Field | Type | Required | Description |
|---|---|---|---|
| `scope` | enum | yes | `local` \| `shared` \| `public` |

## Secrets and redaction

One list of credential patterns (`internal/secrets`) serves two jobs: it decides which artifact bodies are not copied, and it redacts free text.

These rules are the implementation of #51, #59, #37, #65 and #63. The decision record for secret handling is ADR-023, which the Architect is writing; until it is accepted, this section describes what the code does, and ADR-023 wins where they differ.

**What is redacted.** Free text that enters COAL from outside: the user's prompt and the model's last message in a capture event, the text extracted from a transcript, and anything a tool or the web UI writes into a manifest. On a match, only the matched span is replaced with `[redacted: <rule name>]`, for example `Build a tracker with my key [redacted: sk- key] in HTML`. The matched text is never stored, logged or returned. Text with no match is stored byte for byte. The rules cover Anthropic and OpenAI style `sk-` keys, Stripe `sk_`, `rk_` and `pk_live_` keys, Slack (`xoxb-`, `xoxp-`, `xoxa-`, `xoxr-`, `xoxe-`, `xoxs-`, `xapp-`), GitHub (`ghp_`, `gho_`, `ghu_`, `ghs_`, `ghr_` and fine-grained `github_pat_`), GitLab, npm and PyPI tokens, AWS access and temporary keys, the AWS secret access key (only after its name, `aws_secret_access_key` or `aws-secret-access-key`, quoted or not), Google API keys, SendGrid, Twilio, Azure storage `AccountKey=`, JWTs, `Authorization: Bearer` tokens, the password in a netrc line (a line that starts with `machine <host>` or `default` and has the netrc tokens on it, so a sentence that mentions a login and a password is left alone), the user and password in a URL (`scheme://user:pass@host`, the host stays), PEM and PGP private keys (`-----BEGIN ... PRIVATE KEY-----` and `-----BEGIN PGP PRIVATE KEY BLOCK-----`, from the header to the footer; with no footer, such as a prompt cut short, to the next blank line, diff hunk or file header, closing double quote, or the end of the text), and a generic `api_key`, `secret`, `token`, `passwd` or `password` assignment (the key name ends at the keyword, or at the keyword plus `_key`, `-key`, `_value` or `-value`, so `tokenizer: "..."` is not matched) to a quoted value of eight characters or more, and an unquoted `NAME=value` with no spaces around the `=` (a `.env` line or a command-line flag such as `--api-key=...`) when the name is all upper case or all lower case and one of its parts, split on `_` or `-`, is `password`, `passwd`, `secret`, `token` or `apikey`, or is `key` after `api`, `access` or `private`, and the value is eight characters or more. A match covers the whole secret: no character of it is kept. There is no bare-value rule, so a password that is not next to its name is not found.

**Placeholders.** The rules that look at a value skip it only when it is on this list: `<...>`, `${...}` and `{{...}}` (the whole value), the whole values `changeme`, `example`, `password`, `passwd`, `secret`, `token`, `test`, `testing`, `user`, `pass`, `null`, `undefined`, `none`, `empty`, `todo`, `fixme`, `sample` and `string` in any case, a run of three or more `x` or `*`, and any value with whitespace in it (prose). Surrounding quotes and brackets are ignored. A value that only contains one of these words is real: `mychangeme` and `yourpass99` are redacted. There is no "looks like an example" heuristic. In bodies, the JWT, Bearer and generic rules do not apply to test and fixture files.

**Where it is applied.**

1. Capture: the hook redacts the prompt and the last message before the 8,000 character cap, so a key the cap would cut cannot survive as a fragment. `queue.Enqueue` redacts again for every producer, so `queue/` and `queue/failed/` hold no secret.
2. Extraction: the summary and next step taken from a transcript or a message are redacted before they are cut to length.
3. Writes: every manifest write in the store redacts these fields: `intent.summary`, `intent.goal`, `intent.tags`, `state.summary`, `state.nextStep`, `state.openQuestions`, `contexts[].label` and `artifacts[].title`. Ids, hashes, paths, timestamps, enums and provenance are never touched. The one identifier change is credentials in a URI: in `artifacts[].uri` and in a `contexts[].key` that is a URI, a `user:pass@` userinfo is removed (`https://bob:pw@host/x` becomes `https://host/x`), as is a user name that is itself a credential (`https://ghp_...@github.com`); a plain user name such as `git@` stays. The artifact uri is part of the artifact's identity (ADR-019), so identity ignores credentials: two registrations that differ only in userinfo are the same artifact, and an artifact stored with credentials in its uri is matched by its stripped form. This covers fold, `coal_update_state`, `coal_record_intent`, `coal rename`, `coal add`, the web UI, the summarizer and the importer.
4. Reads: the store redacts the same fields when it loads a manifest, so a manifest written before redaction existed never reaches `index.db`, `coal find`, `coal show`, the MCP server or the SessionStart line with its secret. The file on disk is rewritten clean the next time it is written normally; COAL does not rewrite files on read.
   - Index upgrade. An `index.db` written before this behavior holds manifest text unredacted, and SQLite keeps deleted text in free pages. The index schema version is 3. `index.Open` never migrates a file in place: for an existing database at another version, or with no schema row, it drops nothing, changes no row and returns `index.ErrNeedsUpgrade` (SQLite itself may roll back a hot journal, the read-write retry, before the version is read) ("the search index was written by an older version of COAL and must be rebuilt from your manifests; run `coal reindex`, or start any coal command and COAL sets it aside and rebuilds it"). Only a new or empty file is initialized. The first `coal` command after an upgrade (`app.Open`) takes the exclusive `.index.lock`, builds a new file `index.db.rebuild-<random>` (mode 0600) from `manifests/` through the redacting read, folds its log in, overwrites the old `index.db` and its `-wal`, `-shm` and `-journal` files with zeros, renames the new file over `index.db` and removes the old sidecars. A sidecar that is a symlink is removed as a link and its target is left alone; a plain single-link sidecar is zeroed and removed; a hard-linked or other non-regular sidecar is never written or followed, because zeroing it would change the other link. It is renamed inside the data folder to `index.db.broken.<stamp><suffix>` (`-N` is added before the suffix if that name exists), so SQLite cannot replay it into the new index, and the log gives the new name and says it was not zeroed and may still hold old text. If the rename fails, the log says to move the file aside yourself. A stray `-journal` file next to an old index is rolled back by a read-write probe that does not change the journal mode, and only when the file and its sidecars are plain single-link files. If the index cannot be checked or opened, nothing is touched and the error names the file and the next step (#77): busy or locked says to try again; a full disk says to free space; a read-only file or disk, or a permission problem, says to make the file (0600) and its folder (0700) the user's; anything else, such as linked sidecar files, says to move `index.db` and its `-wal`, `-shm` and `-journal` files out of the data folder by hand, after which `coal reindex` or any other command builds a new index. Setting an old or corrupt index aside happens under the exclusive `.index.lock`, after checking again, so two processes never set the same file aside. Every index connection runs `PRAGMA secure_delete=ON`. Limit: a COAL process that had the old index open before the upgrade keeps its handle to the replaced file; its writes are lost and, because the old file was zeroed, its reads fail until it restarts. The zeroing is best effort and cannot reach copies that a filesystem snapshot or an SSD keeps. If the upgrade cannot finish, the log says so, the old index and its sidecars are overwritten with zeros (a linked file is moved but not zeroed) and set aside as `index.db.broken.<time>` (with the same suffixes on the sidecars), the log line reads "the old search index was set aside as [...] and is being rebuilt from your manifests; nothing is lost, and the set-aside files can be deleted", and a fresh index is built from `manifests/`. Nothing is lost, because `manifests/` is the source of truth; `coal reindex` rebuilds the same index. If the old index cannot be set aside, COAL stops and says which file to move. A corrupt `index.db` is zeroed and set aside the same way. `index.db` and its sidecars are 0600; `.git` is 0700. Restart the daemon and any long-running coal processes after upgrading.
5. Scratch: the writer of `sessions/` redacts every string it writes.
6. Summarizer input: when `config.summarizer` is set, the transcript is redacted before it is written to the summarizer command's stdin (each JSON line is decoded, every string is redacted, and the line is written again). There is no option to send it raw. Credentials with no known shape still reach that command, which the user configured.
7. History display: `coal log` passes the git output through the redactor before printing, so old commits show markers. This is display only; the history is not rewritten, and `git log` in the data directory still shows old values.

`intent.summary` has a `maxLength` of 200. When a marker makes it longer, it is cut on a character boundary and never inside a marker. A redacted manifest still validates against the schema; the schema has no redaction flag, and the marker in the text is the signal.

**Limits.**

- Redaction finds what the rules describe. A secret with no known shape, such as a bare password in a sentence, is not found. A value that contains a space, such as a passphrase, is treated as prose and is never redacted by the generic rules; this is a documented limit.
- An assignment with a space around `=` or `:` (`SECRET_TOKEN = abc123def456`, `db_password: hunter2xyz`) is redacted only when the value contains a digit, so code such as `password = form.value` is left alone. A spaced value with no digit is not found. An AWS secret access key written as `aws_secret_access_key` followed by `=` or `:` is redacted as `AWS secret key` when the value is 30 to 64 base64 characters, quoted or not. A longer value is redacted when it is unquoted (`aws_secret_access_key=<value>` becomes `[redacted: env assignment]`, with no length cap) and left whole when it is in quotes. The name followed by plain words (`aws_secret_access_key is <value>`) is not redacted.
- Git history from before this behavior keeps old values. The data directory's `.git` holds every earlier version of `manifests/`, and COAL never rewrites it, because it never deletes user data. Data directories created before `sessions/` was git-ignored also hold `sessions/*.json` (first prompt, working directory, assistant text) in that history. `coal purge` has the same limit: older manifests there keep the plain SHA-256 of a purged body.
- Events already in `queue/failed/`, files in `sessions/` and text in older manifests are not rewritten. `coal queue prune --failed --older-than 30d` moves old failed events to `trash/`.
- `coal purge` does not remove manifest text, `queue/failed/`, `sessions/`, `.git` history, or copies outside the data directory.
- Artifact `ext` objects and unknown manifest fields are not redacted.

**Scrubbing history (you run this, COAL does not).** Close everything that writes to the data directory (`coal serve`, running sessions) and make a copy first, because the rewrite is permanent.

```sh
cp -a ~/.coal ~/.coal.bak
cd ~/.coal
pip install git-filter-repo        # or your package manager
# Drop the old sessions/ files from every commit:
git filter-repo --invert-paths --path-glob 'sessions/*' --force
# Replace exact values everywhere in history. One line per value: <text>==><replacement>.
# For a purged body, replace its old plain hash with the blind hash the current
# manifest now carries (sha256:<64 hex>, from `coal show <id>`), so old commits
# still validate against the schema: sha256:<old 64 hex>==>sha256:<blind 64 hex>
umask 077
replace=$(mktemp)
$EDITOR "$replace"
git filter-repo --replace-text "$replace" --force
shred -u "$replace"                # the file holds the secret; on macOS use rm -P
git reflog expire --expire=now --all && git gc --prune=now --aggressive
coal reindex
```

`coal reindex` rebuilds the index in the existing file. For a data directory that ran an older version, the upgrade above has already replaced the old file, so nothing more is needed. If you find files named `index.db.broken.*` or `index.db.rebuild-<12 hex digits>` in the data directory (an index set aside as corrupt or old, or a rebuild that was interrupted), they have been overwritten with zeros, except a hard-linked file, which COAL cannot zero (zeroing would change the other link), so a renamed, unzeroed link may still hold old text: delete them once you have checked that nothing else needs them.

`git filter-branch --tree-filter` does the same where `git filter-repo` is not available. After the rewrite, delete `~/.coal.bak` once you are sure nothing was lost; it still holds the old values.

## Conformance

A **writer** conforms if every manifest it produces validates against the schema and respects the design rules.

A **reader** conforms if it accepts any valid manifest, ignores unknown fields, and never requires fields marked optional.

A **store** conforms if a user can retrieve every manifest and every referenced artifact body without the store's software (for the reference implementation: the files in `~/.coal/`).

## Open questions for v1.0

- Should `intent` support hierarchy natively, or is `links[rel=partOf]` enough? ADR-017 (Places, PR 19, Proposed) answers this with `links[rel=partOf]` plus an optional manifest `kind` (`project` or `area`). Proposed, not decided.
- How should artifacts larger than a few MB be handled (reference only, no copy)? ADR-017 (PR 19, Proposed) proposes versions kept by reference, built on `versions[]`: such a version records `uri`, `size` and a new `modifiedAt`, sets `skipped: "reference"`, and has no `hash`, so `hash` would become optional on a version only when `skipped` is set. Proposed, not decided; the schema does not carry these fields yet.
- Signing: should manifests carry a signature so other implementers can trust provenance?
- Policy objects (the attention and interruption rules from Phase 3): separate schema, or an `ext` namespace on the manifest?
