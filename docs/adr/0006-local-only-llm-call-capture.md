# 0006 — Local-Only LLM Call Capture with Explicit Egress Consent

- **Status:** Accepted
- **Date:** 2027-01-01

## Context
Diffs and repository metadata are private by definition. Bead `adju-18i`
requires per-call records (tokens, cost, latency, retries, and prompt/response
text) to assess model spend and enable eval replay. `0001`/AGENTS.md require
local-first operation and public-repo hygiene: no real diffs, secrets, or
captured real prompts/responses in committed fixtures. Sending code or
metadata to an LLM provider is an egress event that must never be implicit.

## Decision
Network egress for synthesis requires explicit opt-in: a locally configured
provider plus an explicit synthesis request (CLI flag or dedicated UI action);
presence of config or an API key alone never triggers calls. All `llm_calls`
rows are stored only in the local SQLite database outside the target repo,
never uploaded, telemetry-reported, or committed. Default capture mode is
`full` (store canonical prompt JSON and exact raw response body locally for
replay); an opt-out `metadata` mode stores hashes and counts only. API keys,
auth headers, credential-bearing URLs, and unscrubbed secrets are never
stored or logged; committed fixtures must be synthetic.

## Consequences
- **Good:** Replay and eval are possible from local records; spend/latency are
  auditable; users can see exactly what was sent; privacy boundary is explicit
  and default-off; public-repo hygiene is preserved.
- **Bad / Trade-offs:** Opt-in adds one explicit action/flag; full capture
  stores potentially sensitive paths/text in the local DB (mitigated by local
  storage and `metadata` mode, which forfeits body replay); users manage DB
  retention themselves.

## Alternatives Considered
- **Capture off by default / metadata-only storage:** Safer at rest, but
  defeats the eval-replay purpose of `adju-18i` and makes debugging model
  outputs impossible.
- **Full capture with no opt-out:** Simpler, but removes user control over
  sensitive prompt bodies stored locally.
- **Cloud eval/telemetry or remote trace store:** Better cross-machine
  analysis, but violates local-first and sends private repo data off-machine.
