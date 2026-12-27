# 0003 — Use Pure-Go SQLite (`modernc.org/sqlite`) in WAL Mode

- **Status:** Accepted
- **Date:** 2026-12-26

## Context 
`adju` needs local, persistent storage for review brief runs, metadata, and
generated JSON payloads. Using a cgo-backed SQLite driver (like
`mattn/go-sqlite3`) breaks simple cross-compilation from Linux CI to
`darwin/arm64` and requires platform C toolchains.

## Decision
Use `modernc.org/sqlite` (pure-Go translation of SQLite) with WAL mode enabled,
storing the database in the user data directory (`~/.local/share/adju/`). Run
idempotent schema migrations automatically on startup.

## Consequences
- **Good:** Zero cgo dependencies, seamless `GOOS=darwin GOARCH=arm64`
cross-compilation in CI, no external database server to manage, and concurrent
reads alongside writes via WAL mode.
- **Bad / Trade-offs:** Slightly larger binary size and modestly lower raw write
throughput than cgo SQLite—neither of which is a bottleneck for a single-user
local CLI/UI tool.

## Alternatives Considered
- **`mattn/go-sqlite3`:** Faster and smaller binary, but requires cgo and
platform-specific toolchains for cross-compilation.
- **Flat JSON files on disk:** Simpler to inspect initially, but lacks atomic
updates, indexing, and clean concurrency between `adju run` and `adju serve`.
