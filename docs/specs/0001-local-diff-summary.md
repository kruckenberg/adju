# 0001 — Diff Metadata Viewer

- **Status:** Draft
- **Date:** 2026-12-26
- **ADRs:**
  - [0001](../adr/0001-go-headless-core.md)
  - [0002](../adr/0002-loopback-before-wails.md)
  - [0003](../adr/0003-pure-go-sqlite.md)
- **Contract:** `schemas/meta.v1.json` (exact fields and types owned by PR 1)

## Goal
Extract deterministic git diff metadata for a local repository and ref range,
validate it against `schemas/meta.v1.json`, record runs and cached artifacts in
SQLite, and inspect results in a zero-build loopback web UI with minimal SSE
completion signaling.

## Non-Goals / Deferred
- LLM calls, narrative synthesis, or inferred review intent (deferred).
- Remote issue-tracker or PR integrations (Jira, Linear, GitHub API).
- Diff hunk/line-content rendering in the UI (metadata-only for 0001).
- Workflow/DAG frameworks (use a modest sequential step runner instead).
- Frontend build toolchains, bundlers, or frameworks (plain HTML/JS/CSS only).
- Configurable/themeable layouts, multi-user auth, LAN hosting, or Wails.
- Automatic browser launching from `adju serve` (print the bound URL).
- Derived "stale" run states or dedicated SHA-256 compatibility matrices
  (do not rule SHA-256 out, but do not build special handling now).

## User Flow & Semantics
1. **Base & ref resolution:** Treat `--base` as a review base, not a raw
   commit diff. Resolve the base ref to `base_tip_sha` and the head ref to
   `head_sha`, compute `merge_base_sha = merge-base(base_tip_sha, head_sha)`,
   and inspect the GitHub-style three-dot diff `merge_base_sha..head_sha`.
   Inspect committed changes only (working-tree/untracked changes ignored;
   empty diff is a valid `ok` run). Default base: local `origin/HEAD`, falling
   back to `main`/`master` without fetching. Unrelated histories, shallow
   clones missing the merge-base, and bare repos record a `failed` run with a
   clear diagnostic.
2. **Runs vs. artifacts:** Persist a `runs` row before `resolve_refs` so
   failures have history and step records. Separate `runs` (every invocation:
   `repo_root` normalized to the git repository root, requested base/head refs,
   `base_tip_sha`, `merge_base_sha`, `head_sha`, status, timestamps, cache-hit
   flag) from `artifacts` (cached `meta.v1.json` payloads containing
   `merge_base_sha` and `head_sha`, keyed by
   `(merge_base_sha, head_sha, extractor_version, schema_version)`; the
   payload's own `schema_version` field rides along in the key so contract
   versions never cross-hit; `repo_root` is not part of
   the artifact or key; failed runs are never cached). `--force` bypasses
   cache lookup and upserts/replaces the artifact for that key. Concurrent runs
   for the same key may duplicate extraction work, but a unique constraint and
   upsert keep one artifact per key.
3. **CLI execution:** `adju run [--repo <path>] [--base <ref>] [--head <ref>]
   [--force] [--json]` runs the pipeline and prints a scriptable summary/ID.
   `--repo` defaults to `.` and resolves to the repository root even when
   invoked from a subdirectory.
4. **UI & async runs:** `adju serve` binds strictly to `127.0.0.1` on an
   ephemeral port and prints the URL. `POST /api/runs` validates origin/loopback
   guards, creates a `running` row, kicks off work asynchronously, and returns
   `202 Accepted` with `run_id`. Repo selection defaults to CWD (if a git
   repo) plus recent repos and a free-text path input. On graceful server
   shutdown, cancel server-owned in-flight runs and mark them `failed`; hard
   crashes or killed CLI processes may leave `running` rows with no automatic
   recovery or stale-state derivation in 0001, and SSE for such a row waits
   until client disconnect or server shutdown.

## Execution Model & Hardening
- **Step runner:** Sequential pipeline (`resolve_refs` -> `extract_meta` ->
  `validate_meta`) in a dedicated package (e.g., `internal/runner`), recording
  step name, timestamps, duration, status (`running`/`ok`/`failed`), and short
  error text. Finalize artifact/run status transactionally after validation.
- **Read-only git:** Plumbing commands with explicit hardening flags
  (`--no-ext-diff`, `--no-textconv`, `--no-color`, `--no-show-signature`,
  `-z` parsing), `GIT_OPTIONAL_LOCKS=0`, `GIT_TERMINAL_PROMPT=0`, no network
  calls, and no repo mutation. Avoid hardcoding 40-char SHA assumptions so
  SHA-256 repos are not artificially blocked.
- **Determinism invariants:** Byte-stable JSON output (fixed ordering, no
  timestamps inside the artifact, consistent invalid-UTF-8 replacement, no
  machine-local `repo_root` inside the artifact). Run/API records carry
  timestamps separately. Schema validation fails the run before artifact
  persistence (the failed run and step records are still persisted).
- **Persistence:** `modernc.org/sqlite` in WAL mode (`foreign_keys`,
  `busy_timeout`, versioned migrations, overrideable path for tests) outside
  the repo. `meta.v1.json` is a logical JSON artifact stored in SQLite.
- **Embed layout:** Dedicated `ui/` and `schemas/` Go packages owning their
  own `//go:embed` directives so `internal/web` and validators share one
  source of truth.
- **Loopback & UI safety:** Reject cross-origin mutations (`Origin` /
  `Sec-Fetch-Site` or startup token); refuse non-loopback binds. UI uses
  `textContent` only (no `innerHTML`), restrictive CSP, and no external
  assets.

## HTTP / SSE Contract
- `GET /api/repos` — CWD repo (if any) plus recent repos.
- `GET /api/runs` — ordered recent runs (with optional repo filter and limit),
  including run timestamps.
- `GET /api/runs/{id}` — run metadata, step records, and `meta.v1.json`.
- `POST /api/runs` — async trigger returning `202 Accepted` with `run_id`.
- `GET /events?run_id={id}` — SSE stream that immediately checks current SQLite
  status (avoiding fast-run races) and polls SQLite for terminal
  `ok`/`failed` events, closing immediately after emitting the terminal event;
  client fetches full payload via `GET /api/runs/{id}`.

## Planned PR Stack
1. **Schema & fixture:** `schemas/` embed package, `meta.v1.json`, and fixture.
2. **Store:** `internal/store` SQLite WAL migrations, run/artifact keying,
   and tests.
3. **Runner & crawler:** `internal/runner` and `internal/codecrawl` with
   hostile-config tests.
4. **CLI:** `cmd/adju` (`run` pipeline wiring, `--repo`/`--json`/`--force`
   flags, output and exit behavior).
5. **Loopback web & UI:** `internal/web` (async runs, guards, SSE, graceful
   shutdown), and `ui/` embed package.

## Acceptance Criteria
- Fixture and all generated artifacts pass `schemas/meta.v1.json` validation;
  invalid output fails before artifact persistence.
- Repeated runs on identical SHAs reuse cached artifacts unless `--force`
  (which re-extracts and upserts the stored payload), while still recording run
  history and surfacing failures (including shallow clones / unrelated
  histories).
- Hostile local git config does not execute helpers or mutate the repo.
- `adju serve` rejects non-loopback binds and cross-origin mutations, delivers
  terminal SSE events (including cross-process and pre-finished runs), closes
  on terminal event, and renders escaped metadata. Graceful shutdown marks
  server-owned in-flight runs `failed`.
- `go test ./...` and `CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build ./cmd/adju`
  pass.
