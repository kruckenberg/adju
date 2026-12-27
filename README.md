# adju

Personal software to make human-in-the-loop code review more effective, more
efficient, and less painful. 

Agents equipped with the right tools are already strong at finding local bugs,
syntax errors, and narrow defects. They're still poor at judging tradeoffs,
evaluating alternatives, picking good abstractions, deciding which risks are
acceptable, or questioning whether a change actually solves the right problem in
the context of the broader system. For now, at least, humans must make these 
higher-leverage judgments. `adju` aims to help humans make them.

Raw diffs are a poor review artifact; the view they provided is blinkered. 
`adju` replaces diffs with a human-centered review brief:
- groups and orders changes into easier-to-comprehend chunks
- takes a wider view of the change
- highlights alternatives and tradeoffs

## Status
Early development. Specs, schemas, and interfaces are still taking shape; see
`docs/specs/` for what is currently scoped and `docs/adr/` for accepted
decisions.

## Development
- **Build:** `go build ./cmd/adju`
- **Cross-compile check (Linux -> macOS arm64):**
  `CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build ./cmd/adju`
- **Run CLI:** `adju run --base <ref> --head <ref>`
- **Run UI server:** `adju serve` (binds to `127.0.0.1` on an ephemeral port)

## Project Layout
- `cmd/adju/` — CLI entrypoint
- `internal/store/` — local SQLite (WAL) operational state and caching
- `internal/codecrawl/` — repository and git diff inspection
- `internal/web/` — loopback HTTP API, SSE notifications, embedded UI
- `schemas/` — versioned JSON artifact contracts
- `ui/` — embedded browser UI assets
- `docs/adr/` — accepted architectural decisions
- `docs/specs/` — capability specifications

## Where to Look First
- `AGENTS.md` — repo conventions and working rules
- `docs/architecture.md` — big-picture shape and non-binding future directions
- `docs/specs/` — current implementation specs

