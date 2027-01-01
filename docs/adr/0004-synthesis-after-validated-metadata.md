# 0004 — Gate LLM Synthesis Behind the Validated Metadata Contract

- **Status:** Accepted
- **Date:** 2027-01-01

## Context
Spec `0001` deliberately deferred LLM calls, narrative synthesis, and inferred
review intent, and its deterministic pipeline ends in `validate_meta` with a
validated `meta.v1` artifact. Adding model calls earlier or inside extraction
would mix non-deterministic, spend-incurring, and privacy-sensitive behavior
into the deterministic core, and could send unvalidated or hostile inputs to
an external provider.

## Decision
Add LLM narrative synthesis as a separate, default-off runner stage strictly
after `validate_meta`: `resolve_refs -> extract_meta -> validate_meta ->
synthesize_narrative`. It consumes only a validated `meta.v1` artifact, runs
only on explicit user opt-in, never runs when metadata validation fails, and
its failure never invalidates or modifies the cached metadata artifact. Any
additional prompt context (diffs, code crawl) must be introduced later as a
named, hashed context pack via its own spec/ADR.

## Consequences
- **Good:** The deterministic pipeline and its cache/tests stay clean; there
  is a crisp authorization/validation boundary before any egress; synthesis
  failures are isolated in their own step and call records; metadata cache
  hits and synthesis cache hits can vary independently.
- **Bad / Trade-offs:** V1 narratives can only reason from metadata (paths,
  statuses, line counts), so framing is initially less rich; synthesis adds a
  second artifact/cache concept and run-status nuance (`failed` synthesis with
  still-valid cached metadata).

## Alternatives Considered
- **Synthesize during `extract_meta`:** Fewer stages, but couples
  non-deterministic network calls to deterministic extraction and risks
  sending unvalidated metadata.
- **Standalone `adju synthesize` tool/daemon:** Keeps extraction pure, but
  fragments the single-binary, single-pipeline model and complicates
  provenance/run history and loopback UI flow.
- **Pre-generate narratives eagerly for every run:** Simplifies the UI, but
  breaks default-off privacy and incurs uncontrolled cost.
