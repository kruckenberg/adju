---
description: Find ready Beads work, claim it, and plan the implementation
argument-hint: "[bead-id]"
---
Run `bd prime`, then find work to do:

- If an ID was given: `$1`, run `bd show` on it.
- Otherwise run `bd ready` and pick the highest-priority unblocked issue. If
nothing is ready, report blockers with `bd list --status=open` and stop.

Then:
1. Show me the issue details (title, description, priority, blockers) and wait
   for my go-ahead before claiming.
2. On approval, claim it with `bd update <id> --claim` and read the linked
   specs/docs (`docs/specs/`, `docs/adr/`, `schemas/`) as needed.
3. Unless the change is trivial, create a feature branch first, per the
   AGENTS.md convention. Trivial changes (small docs/config/prompt updates) may
   go straight to `main` with a descriptive commit note — skip `/pr`, and
   `/close` will use its `main` path.
4. Present a short implementation plan — files to touch, tests to write, and
   which repo invariants from AGENTS.md apply — before writing any code.

Never commit `.beads/issues.jsonl` on a feature branch. `bd` commands may
auto-export it into the working tree; if so, run `git restore
.beads/issues.jsonl` before committing code. Beads bookkeeping is synced
directly to `main` by `/close`, never included in a PR.

Do not commit or push anything without my approval.
