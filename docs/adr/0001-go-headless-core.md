# 0001 — Use a Single Go Binary for Core and CLI

- **Status:** Accepted
- **Date:** 2026-12-26

## Context 
`adju` needs to run reliably across both Linux (home) and macOS `arm64` (work),
distribute easily as a self-updating GitHub release artifact, and orchestrate
local `git` / `rg` processes alongside an embedded web UI without requiring
users to manage Node, Python, or background daemons.

## Decision 
Build the core engine, CLI, loopback server, and embedded SPA (`//go:embed`) as
a single Go binary named `adju`. All code crawling and DAG orchestration live in
Go packages under `internal/`.

## Consequences
- **Good:** Single-file distribution, straightforward cross-compilation, fast
startup, no runtime version drift between machines, and clean `os/exec`
subprocess handling.
- **Bad / Trade-offs:** Frontend changes still require a separate build step to
produce static assets before embedding into the Go binary.

## Alternatives Considered
- **TypeScript / Node (or Bun) CLI:** Fast UI/schema ergonomics, but heavier
runtime/distribution story for a cross-platform self-updating local tool.
- **Rust:** Smaller binaries and strong safety, but slower iteration speed for a
personal tool that is mostly I/O, subprocess orchestration, and JSON plumbing.
