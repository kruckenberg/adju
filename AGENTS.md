**Adju** (*adjutant*) is a local-first, human-in-the-loop review brief tool written in Go. It replaces raw unified diffs with structured, inspectable review briefs and read-only code-crawling affordances.

## Hard Invariants
- **Single binary:** Everything ships in one `adju` executable (CLI + loopback HTTP/SSE server + embedded SPA via `//go:embed`). Do not add separate daemon processes or runtime dependencies.
- **Pure Go / zero cgo:** Use `modernc.org/sqlite` (WAL mode) so Linux CI can cross-compile `darwin/arm64` cleanly. Do not introduce cgo dependencies.
- **Read-only code crawling:** `internal/codecrawl` must never mutate the target repository's working tree. Use read-only `git` commands, explicit arg slices (no shell interpolation), or isolated temporary snapshots.
- **Public repo hygiene:** Never commit real/work repos, diffs, tokens, or Jira URLs. All fixtures in `fixtures/` must be synthetic or from public OSS repos. Keep private data in gitignored `local-fixtures/`.
- **Contract-first:** Validate DAG stage outputs and fixtures against the JSON Schemas in `schemas/`.

## Commands
- **Run tests:** `go test ./...`
- **Build binary:** `go build ./cmd/adju`
- **Tidy dependencies:** run `go mod tidy` after adding or changing a dependency so the `go.mod` direct/indirect classification stays accurate.
- **Run locally:** `adju run --repo . --base main --head HEAD`
- **Start UI:** `adju serve` (binds `127.0.0.1`, ephemeral port by default)

## Key Pointers (Read On Demand)
- **Task tracking (Beads):** `.beads/AGENTS.md` — read before creating, claiming, updating, or closing tasks (`bd`).
- **Current architecture:** `docs/architecture.md` — living map of the system as built.
- **Active specs:** `docs/specs/` — scoped feature specs and acceptance criteria.
- **Decision records:** `docs/adr/` — immutable ADRs (do not edit old ADRs; add a new one to supersede).
- **Executable contracts:** `schemas/` — authoritative JSON Schemas (e.g., `schemas/brief.v1.json`).
- **Synthetic fixtures:** `fixtures/` — deterministic inputs and expected outputs for tests and evals.

## Working Conventions
- Put ephemeral scratchpads, draft prompts, and throwaway logs in gitignored `.work/`.
- Use feature branches and PRs for meaningful vertical slices (so `adju` can dogfood its own PRs). Small docs/chore/bookkeeping updates can go straight to `main`.
- **Branch naming:** `<type>/<bead-id>-<short-slug>` (e.g. `feat/adju-l6l.1-meta-v1-contract`). Use the child issue ID for issue-scoped work (it already carries the epic prefix); use the epic ID alone for cross-cutting/epic branches. Types: `feat`, `fix`, `docs`, `refactor`, `test`, `chore`.
- **Beads bookkeeping on main only:** Never commit `.beads/issues.jsonl` on a feature branch or include it in a PR diff. Sync it with `chore: sync beads state (<ids>)` commits directly to `main` via `/close`. Trivial bead changes may skip the feature branch/PR and be `/close`d directly on `main`.
- Always run `go test ./...` before closing a task or opening a PR.
