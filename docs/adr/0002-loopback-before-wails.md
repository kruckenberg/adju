# 0002 — Serve the UI via Loopback HTTP and SSE

- **Status:** Accepted
- **Date:** 2026-12-26

## Context
`adju` needs a local UI to list runs, trigger new briefs, stream DAG step
progress in real time, and inspect structured output. Bundling a desktop shell
(like Wails or Electron) early adds native WebView dependencies, packaging
complexity, and OS-specific friction.

## Decision
Bind a standard `net/http` server strictly to `127.0.0.1` (ephemeral port by
default). Serve the embedded SPA from `//go:embed` and stream DAG step
transitions over Server-Sent Events (`GET /events?run_id=...`).

For basic localhost hygiene on mutating `POST` routes, reject cross-origin
requests via `Origin` / `Sec-Fetch-Site` headers (or a lightweight per-process
startup token) rather than adding cookie-based CSRF machinery.

## Consequences
- **Good:** Zero native GUI dependencies, easy cross-compilation, simple
  browser DevTools debugging, and clean separation between the HTTP/SSE API and
  the frontend.
- **Bad / Trade-offs:** Users open a browser tab instead of launching a native
  window, and the server must enforce loopback-only binding to avoid accidental
  LAN exposure.

## Alternatives Considered
- **Wails / Tauri desktop app:** Better native-app feel, but introduces
  cgo/WebView build requirements that complicate headless Linux CI
  cross-compilation.
- **WebSockets:** Bi-directional by design, but unnecessary since progress
  streaming is strictly server-to-client and commands fit cleanly over standard
  HTTP `POST`.
