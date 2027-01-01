# 0007 — Cache Narrative Synthesis by Content Key and Record Provenance

- **Status:** Accepted
- **Date:** 2027-01-01

## Context
LLM output is not byte-deterministic, even at low temperature. `0001` already
caches deterministic `meta.v1` artifacts by
`(merge_base_sha, head_sha, extractor_version, schema_version)`, but a
narrative depends additionally on the prompt template, prompt context,
provider/model, sampling params, and output schema. Re-synthesizing
unchanged inputs wastes tokens/money, and silently reusing output across a
changed model or prompt would corrupt provenance and evals.

## Decision
Cache validated narratives in a `narratives` table keyed by a 64-hex
`synthesis_key` over
`(merge_base_sha, head_sha, meta_schema_version, source_meta_sha256,
prompt_template_hash, context_hash, provider, model, params_hash,
narrative_schema_version)`. Any change to inputs, prompt, context, model,
params, or schema yields a new key. `--force` bypasses lookup and
re-synthesizes, upserting that key. Every provider attempt is recorded in
`llm_calls` with the same `synthesis_key`, so cache hits, fresh calls, retries,
and captured prompts/responses are auditable and replayable. Determinism
applies to prompt construction/hashing and key derivation, not to fresh model
output.

## Consequences
- **Good:** No repeat spend for identical inputs/config; cache keys make
  silent cross-model or cross-prompt reuse impossible; captured call records
  support offline eval replay; failed synthesis never poisons the cache.
- **Bad / Trade-offs:** Extra SQLite storage for narratives and call records;
  any prompt tweak or model swap forces new synthesis; cached outputs are only
  as good as the recorded provenance, so incomplete capture (`metadata` mode)
  limits replay.

## Alternatives Considered
- **No cache (synthesize every run):** Simplest keying, but repeated cost and
  latency for unchanged review artifacts.
- **Key only by SHAs (like `artifacts`):** Reuses output across changed
  prompts/models, producing mismatched provenance and silent eval errors.
- **Rely on temperature 0 for reproducibility:** Not guaranteed by providers
  and still incurs network cost every run.
