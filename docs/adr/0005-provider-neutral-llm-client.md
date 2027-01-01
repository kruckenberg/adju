# 0005 — Provider-Neutral LLM Client over `net/http`

- **Status:** Accepted
- **Date:** 2027-01-01

## Context
`adju` is a single pure-Go binary with zero cgo and must cross-compile cleanly
to `darwin/arm64`. Model providers and model ids change frequently, and tests
must never depend on live external APIs. We need a narrow way to send one
bounded chat-style prompt and capture the exact response, usage, and latency
for local records/replay.

## Decision
Define a provider-neutral client boundary in a dedicated pure-Go package
(e.g. `internal/synth`) with explicit request/response types (messages, model,
canonical params, raw response, usage, provider request id, finish reason).
Adapters are implemented directly with `net/http` + `encoding/json`; the first
adapter targets an OpenAI-compatible chat-completions endpoint with locally
configured base URL, model, and an API key referenced by environment-variable
name only. Retries, timeouts, response-size caps, and call-record capture live
in the shared client layer, not in adapters. No vendor SDK, cgo, shell-out
client, or external daemon is added.

## Consequences
- **Good:** No SDK lock-in or dependency bloat; pure-Go cross-compilation
  stays intact; tests run against `httptest` fake/replay providers; swapping
  to a local model server is just a base-URL/config change; the shared client
  can guarantee consistent retry/capture/redaction behavior.
- **Bad / Trade-offs:** We own wire-format mapping, usage parsing, and error
  normalization per adapter; vendor-specific features (tools, streaming,
  caching headers, prompt caching) are not exposed until designed.

## Alternatives Considered
- **Vendor SDKs (e.g. official Go clients):** Faster feature coverage, but
  dependency churn, heavier binaries, and inconsistent capture/testing hooks.
- **Shelling out to a CLI or `curl`:** Avoids Go code, but adds a runtime
  dependency, complicates secret handling and timeouts, and weakens test
  determinism.
- **Plugin/registry multi-provider framework now:** Flexible on paper, but
  speculative abstraction before a second provider exists.
