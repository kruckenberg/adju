# 0002 — LLM Narrative Synthesis

- **Status:** Draft
- **Date:** 2027-01-01
- **ADRs:**
  - [0004](../adr/0004-synthesis-after-validated-metadata.md)
  - [0005](../adr/0005-provider-neutral-llm-client.md)
  - [0006](../adr/0006-local-only-llm-call-capture.md)
  - [0007](../adr/0007-content-keyed-synthesis-cache.md)
- **Contract:** Draft (field tables below). `schemas/narrative.v1.json` and
  the `llm_calls` migration land with bead `adju-18i`.

## Goal
Turn a validated `meta.v1` diff metadata artifact (`0001`) into a structured,
human-facing narrative review brief that helps a reviewer frame a change:
what changed, how it groups, and which tradeoffs or questions deserve human
judgment. Preserve the deterministic metadata pipeline untouched, keep LLM use
default-off and explicitly opted in, and record every model call locally
(tokens, cost, latency, prompts/responses) so model spend, behavior, and eval
replay are inspectable without any data leaving the machine.

This spec is the anchor for follow-up work. It defines the stage's placement,
model/prompt strategy, determinism/caching stance, privacy stance, and the
call-record contract implemented by bead `adju-18i`.

## Non-Goals / Deferred
- Implementation in this slice: no Go code, JSON Schema files, DB migrations,
  CLI flags, or UI changes here. Those land with `adju-18i` and follow-up PRs.
- Autonomous verdicts, findings, approval decisions, or inferred review intent
  ("bug here", "ship it"). Synthesis frames and surfaces questions; the human
  decides.
- Agentic tool loops, multi-turn conversations, or repository-wide crawling
  inside the model call. V1 is one bounded prompt -> one structured response
  per validated artifact.
- Prompt context beyond `meta.v1`: diff hunks, file contents, and code-crawl
  context require a named, hashed context pack added by a later spec/ADR.
- Remote issue-tracker or PR integrations, posting review comments, or
  writing to the target repository.
- Cloud-hosted storage of call records, telemetry, analytics, or evaluation
  uploads.
- Streaming token output, ensembles, or multi-provider fallback/fanout.
- Fine-tuning or a standalone eval harness (the call-record contract in
  `adju-18i` makes those possible later).
- Configurable/themeable UI, Wails, or non-loopback serving (still governed by
  `0001` and ADRs 0002–0003).

## User Flow & Semantics
1. **Opt-in only:** Synthesis is disabled by default. No network call happens
   unless a provider is configured locally **and** the user explicitly requests
   synthesis for a run (CLI flag such as `--synthesize`, or an explicit UI
   action). An API key in the environment or a populated config file never
   triggers calls implicitly. Configuration lives outside the target repo;
   keys are referenced by environment-variable name, never stored in SQLite,
   command output, or call records.
2. **Pipeline position:** The stage is strictly ordered after `validate_meta`:
   `resolve_refs -> extract_meta -> validate_meta -> synthesize_narrative`.
   Synthesis consumes only the validated `meta.v1` artifact (and its bound
   SHAs); it never reads raw git output directly and never runs when metadata
   validation fails. With synthesis disabled, run semantics are identical to
   `0001`.
3. **Run and step status:** When synthesis is requested, the run is `ok` only
   if both `validate_meta` and `synthesize_narrative` succeed. A failed
   synthesis marks the `synthesize_narrative` step (existing `steps` table)
   and the run `failed`, while leaving the validated `meta.v1` artifact cached
   and unchanged. Model calls are recorded in `llm_calls`, never in `steps`.
   A metadata cache hit may still be a synthesis miss (and vice versa); a run
   that reuses a narrative makes no provider call.
4. **Prompt construction from `meta.v1`:** The prompt is built deterministically
   from the stored, validated `meta.v1` payload (canonical JSON, fixed field
   ordering) plus a versioned embedded template (e.g. `synthesize.v1`). It
   contains no timestamps, no `repo_root`, no machine-local paths, and no
   credentials. File paths and other artifact strings are untrusted data:
   they are JSON-encoded and delimited as data, never concatenated as
   instructions. The prompt instructs the model to describe only what is
   present in the metadata and to express uncertainty where metadata cannot
   show intent; it must not fabricate diffs or code.
5. **Output (`narrative.v1` draft):** The model returns structured JSON,
   validated against `schemas/narrative.v1.json` and binding invariants before
   persistence. Invalid or partial output is never stored as a narrative
   artifact. Draft fields:

   | Field | Type | Required | Description |
   | --- | --- | --- | --- |
   | `schema_version` | string (`const "narrative.v1"`) | yes | Contract version of this artifact. |
   | `merge_base_sha` | git SHA | yes | Copied from the source `meta.v1` artifact. |
   | `head_sha` | git SHA | yes | Copied from the source `meta.v1` artifact. |
   | `source_meta_sha256` | 64-hex string | yes | SHA-256 of the stored validated `meta.v1` payload bytes. |
   | `summary` | string | yes | Short framing of the change (no file content claims beyond metadata). |
   | `chunks` | array of `{ title: string, body: string, files: [string] }` | yes | Thematic groupings for review; `files` entries must be a subset of paths present in the source artifact. May be empty. |
   | `tradeoffs` | array of strings | yes | Neutral tradeoffs/risks suggested by the change shape; may be empty. |
   | `open_questions` | array of strings | yes | Questions for the human reviewer; may be empty. |

   Provenance (provider, model, prompt template/hash, usage, cost, latency)
   lives in the store rows and `llm_calls`, not in the narrative payload.
   Validation must also enforce that `merge_base_sha`/`head_sha` equal the
   source artifact and that chunk file references are a subset of the source
   artifact's `files[].path`/`old_path` entries.
6. **Empty diff:** A valid `meta.v1` artifact with `files_changed == 0`
   short-circuits synthesis with no network call and no `llm_calls` row: the
   stage succeeds and persists a deterministic, schema-valid empty narrative
   stating no files changed.
7. **Model/prompt strategy:** A provider-neutral request (system + user
   message, model id, sampling params) is sent to a configured adapter (ADR
   0005). Defaults are low-variance sampling (e.g. temperature `0`, fixed
   `max_tokens` cap) and are canonicalized into `params_json` and its hash.
   Prompt template changes require bumping the template version; the template
   hash and rendered prompt hash are recorded. Retries never change the prompt
   except for an explicit repair attempt (if implemented), which is recorded
   as its own attempt with its own prompt hash.
8. **Determinism and caching:** Prompt construction and hashing are
   deterministic; model output is not promised to be byte-identical across
   fresh calls. Narratives are cached by a content key that includes SHAs,
   meta payload/schema version, prompt template hash, context hash, provider,
   model, params hash, and narrative schema version (ADR 0007). Re-running with
   identical inputs/config reuses the cached narrative with no provider call;
   `--force` bypasses cache lookups and re-synthesizes/upserts. `llm_calls`
   rows enable offline replay and evaluation from captured prompts/responses.
9. **Human-in-the-loop and local-first:** The narrative is an explicitly
   machine-generated, advisory artifact shown with provenance (provider,
   model, prompt version, fresh vs cached) alongside the deterministic
   metadata. The UI renders it as untrusted text (`textContent`, no
   `innerHTML`), never auto-acts on it, and never mutates the repo or posts
   anywhere. All call records stay in the local SQLite database outside the
   target repo. Captured prompts/responses are never committed to fixtures
   (committed fixtures must be synthetic; see ADR 0006).

## Execution Model & Hardening
- **Runner stage:** Add `synthesize_narrative` to the sequential step runner
  after `validate_meta`, recording a normal `steps` row. Provider call
  attempts are recorded separately in `llm_calls` (below). The stage returns
  either a validated narrative from cache or a fresh call sequence. A viewer
  must be able to tell fresh synthesis from a cache hit (e.g., via a nullable
  cache-hit flag/association on the run or step; exact store shape lands with
  implementation).
- **Provider client:** One provider-neutral `Complete(ctx, request)` boundary
  in a dedicated package (e.g., `internal/synth`), implemented on standard
  `net/http` + `encoding/json` (ADR 0005). First adapter targets an
  OpenAI-compatible chat-completions endpoint with locally configured base
  URL and model. No vendor SDKs, no cgo, no external helper processes.
- **Network hardening:** Non-loopback endpoints require HTTPS; the client
  must not follow redirects to another origin; per-attempt timeout (default
  e.g. 60s, bounded) and response-body size cap (e.g. 1 MiB) apply. Context
  cancellation propagates from CLI signals and server shutdown (`0001`).
- **Bounds and retries:** At most two attempts per synthesis request (one
  retry) for transient transport errors, HTTP 429/5xx, timeouts, or
  schema-invalid/truncated output. Auth/request 4xx errors (e.g. 401/403/400)
  fail fast. Each attempt is a separate `llm_calls` row sharing the same
  `synthesis_key`.
- **Secret hygiene:** API keys are read from an env var named in config and
  attached only to the configured provider request. Keys, auth headers,
  query-string secrets, and full request URLs with credentials must never be
  persisted, logged, or returned by the API/UI. Error strings are truncated
  and scrubbed.
- **Store integration:** Call records live in the same local SQLite database
  (WAL, versioned migrations) as `0001`; records are keyed to
  `synthesis_key` and optionally `run_id`. `narratives` (cached validated
  payloads) are keyed by `synthesis_key` with upsert semantics mirroring
  `artifacts`. No record is ever written inside the target repository.

### Cache Key Contract
`narrative_cache_key` is a 64-char lowercase hex SHA-256 over a canonical
JSON object with these fields, in fixed key order:

| Key field | Source |
| --- | --- |
| `merge_base_sha`, `head_sha` | Validated `meta.v1` artifact |
| `meta_schema_version` | Validated `meta.v1` `schema_version` (`meta.v1`) |
| `source_meta_sha256` | SHA-256 of stored validated `meta.v1` payload bytes |
| `prompt_template_hash` | SHA-256 of the embedded prompt template bytes |
| `context_hash` | SHA-256 of the canonical context pack; for metadata-only v1, SHA-256 of empty bytes |
| `provider` | Provider adapter identifier (e.g. `openai-compatible`) |
| `model` | Configured model id |
| `params_hash` | SHA-256 of canonical `params_json` |
| `narrative_schema_version` | `narrative.v1` |

Cached `narratives` rows store the cache-key fields above, the validated
payload, and timestamps; a unique constraint on `synthesis_key` plus upsert
keeps one current narrative per key. `--force` bypasses lookup and replaces
the payload; failed synthesis never writes a narrative row.

### LLM Call Record Contract (implemented by `adju-18i`)
Every provider attempt writes exactly one row to a dedicated `llm_calls`
table (never `steps`). Logical retries and repair attempts share
`synthesis_key` and are distinguished by `attempt`. Rows are immutable except
for finalizing `finished_at`/outcome fields while an attempt is in flight.

| Column | Type | Null? | Description |
| --- | --- | --- | --- |
| `id` | INTEGER PK AUTOINCREMENT | no | Attempt record id. |
| `run_id` | INTEGER REFERENCES `runs(id)` ON DELETE CASCADE | yes | Owning run; `NULL` allowed for offline replay/eval tooling. |
| `synthesis_key` | TEXT (64-hex) | no | Cache key from the table above; groups attempts for the same logical synthesis. |
| `attempt` | INTEGER (>= 1) | no | 1-based attempt number within `(run_id, synthesis_key)`; includes transport retries and repair attempts. |
| `provider` | TEXT | no | Provider adapter id actually used. |
| `model` | TEXT | no | Model id actually requested. |
| `prompt_template_version` | TEXT | no | Prompt template version (e.g. `synthesize.v1`). |
| `narrative_schema_version` | TEXT | no | Requested output schema (e.g. `narrative.v1`). |
| `params_json` | TEXT | no | Canonical JSON of request params (temperature, max tokens, etc.); never contains secrets. |
| `prompt_sha256` | TEXT (64-hex) | no | SHA-256 of the canonical prompt messages JSON, computed in both capture modes. |
| `prompt_json` | TEXT | yes | Canonical JSON of the provider-neutral chat messages actually sent; `NULL` when `capture_mode = 'metadata'`. |
| `response_sha256` | TEXT (64-hex) | yes | SHA-256 of the exact raw response bytes; `NULL` if no response body was received. |
| `response_text` | TEXT | yes | Exact raw response body received; `NULL` when no response or `capture_mode = 'metadata'`. |
| `capture_mode` | TEXT | no | `full` (default) or `metadata`; governs whether `prompt_json`/`response_text` are stored. |
| `status` | TEXT | no | `ok`, `failed`, or `cancelled`. |
| `error_kind` | TEXT | yes | On non-`ok`: `auth`, `http_status`, `rate_limit`, `timeout`, `network`, `invalid_response`, `cancelled`, or `client_error`. |
| `error` | TEXT | yes | Short scrubbed diagnostic (no keys/headers/URLs); truncated. |
| `http_status` | INTEGER | yes | Provider HTTP status when a response was received. |
| `provider_request_id` | TEXT | yes | Provider correlation id when returned. |
| `finish_reason` | TEXT | yes | Provider finish reason (e.g. `stop`, `length`). |
| `started_at` | TEXT (ISO-8601 UTC ms) | no | Attempt start. |
| `finished_at` | TEXT (ISO-8601 UTC ms) | yes | Attempt terminal timestamp; required for terminal rows. |
| `latency_ms` | INTEGER (>= 0) | yes | Wall-clock attempt latency including response body read; required when terminal. |
| `prompt_tokens` | INTEGER (>= 0) | yes | Input token count; `NULL` when unknown. |
| `completion_tokens` | INTEGER (>= 0) | yes | Output token count; `NULL` when unknown. |
| `total_tokens` | INTEGER (>= 0) | yes | Total tokens (`prompt + completion` when both known); `NULL` when unknown. |
| `usage_source` | TEXT | yes | `provider_reported` or `estimated`; `NULL` when token counts are unknown. |
| `cost_usd_micros` | INTEGER (>= 0) | yes | Cost in micro-dollars (10^-6 USD); integer to avoid float drift; `NULL` when unknown. |
| `cost_source` | TEXT | yes | `provider_reported`, `price_table`, or `unknown`. |
| `pricing_version` | TEXT | yes | Version of the in-code price table when `cost_source = 'price_table'`. |
| `response_valid` | INTEGER (boolean 0/1) | yes | 1 if the response parsed and passed narrative schema + binding checks, 0 if invalid; `NULL` if not evaluated (transport/cancel failure). |
| `validation_error` | TEXT | yes | Short schema/binding error when `response_valid = 0`. |
| `created_at` | TEXT (ISO-8601 UTC ms) | no | Row insert timestamp. |

Contract notes for `adju-18i`:
- Store the same columns via a store API that enforces the checks and indexes
  `(run_id)` and `(synthesis_key)`.
- `full` capture is the default for the local DB because replay/eval needs
  prompt and raw response bodies; `metadata` capture stores hashes/counts only
  and makes body replay impossible for those rows.
- Never store API keys, auth headers, or unscrubbed URL query strings; never
  include captured real prompts/responses in `fixtures/` or other tracked
  files.
- Local read access for the UI/API may be added with `adju-18i`/follow-ups
  under `0001`/ADR 0002 loopback/origin guards; full prompt/response bodies
  must not be exposed to non-loopback clients.

## Failure Semantics
| Condition | Behavior |
| --- | --- |
| Synthesis not enabled | No network, no `llm_calls` row, no stage; behavior identical to `0001`. |
| Provider config missing/incomplete when synthesis requested | Fail before any network call: `synthesize_narrative` step and run `failed` with a clear config error; no call record. |
| `validate_meta` failed | Synthesis never invoked; no network; no narrative; no call record. |
| Valid empty diff (`files_changed == 0`) | No network call, no call record; deterministic empty narrative persisted and step `ok`. |
| Auth/request 4xx | Fail fast (no retry); one `failed` call record with `error_kind` and scrubbed `error`; step/run `failed`. |
| 429/5xx, timeout, transient network error | Retry at most once; each attempt recorded; success on the second attempt yields `ok`; otherwise step/run `failed`. |
| Invalid/truncated response | Record attempt with `response_valid = 0`/`validation_error`; retry at most once; invalid output never persisted as narrative; persistent failure marks step/run `failed`. |
| Cancelled (SIGINT/server shutdown) | Propagate context cancellation; mark in-flight call record `cancelled` if written; never persist a narrative; run finalized per `0001` shutdown semantics. |
| Narrative cache hit | No provider call, no new call record; step `ok` and cache hit surfaced. |
| Synthesis failure after valid metadata | `meta.v1` artifact remains cached/valid; run is `failed` when synthesis was requested; rerun reuses metadata and retries synthesis. |

## Planned Follow-Ups
1. **`adju-18i` (this contract):** `llm_calls` migration/store API and
   call-record capture primitives per the table above; no live provider calls
   required yet.
2. **Provider + prompt layer:** `internal/synth` provider-neutral client,
   first OpenAI-compatible adapter, deterministic prompt builder, replay/fake
   adapter for tests.
3. **Synthesis stage + schema/cache:** `schemas/narrative.v1.json`,
   `narratives` cache table/key, `synthesize_narrative` runner stage, CLI
   `--synthesize` opt-in, config wiring.
4. **UI/provenance:** narrative rendering with provenance and local
   call-record inspection under loopback guards.
Further context packs (diffs/code crawl) require their own spec/ADR.

## Acceptance Criteria
- [ ] With synthesis disabled, `adju run` and `adju serve` make zero LLM
      network calls and preserve `0001` behavior.
- [ ] Synthesis runs only after `validate_meta` succeeds and consumes only the
      validated `meta.v1` artifact; validation failure yields no network call
      and no call record.
- [ ] Prompt construction is deterministic for identical inputs/config,
      excludes local paths/timestamps/secrets, and records the rendered prompt
      SHA-256.
- [ ] Provider abstraction is pure Go `net/http` with no SDK/cgo dependency;
      `go test ./...` uses only fake/replay providers and never makes live
      external calls.
- [ ] Every provider attempt writes one `llm_calls` row with the documented
      fields (tokens, cost, latency, capture, retries as separate rows,
      scrubbed errors, no keys/secrets).
- [ ] Responses are validated against `schemas/narrative.v1.json` and bound to
      source SHAs/meta payload/paths before persistence; invalid output is
      never stored as a narrative.
- [ ] Narrative caching follows the content-key contract: identical inputs
      reuse with no network call and no new call record; `--force`
      re-synthesizes and upserts.
- [ ] Egress is opt-in and HTTPS-required off-loopback; call records stay in
      local SQLite only, support `full`/`metadata` capture modes, and no real
      captured prompts/responses appear in committed fixtures.
- [ ] Retry, timeout, cancellation, empty-diff, and failure semantics match the
      table above.
- [ ] `go test ./...` and `CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build ./cmd/adju`
      pass.
