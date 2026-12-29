---
description: Finish the current Beads task — file follow-ups, run quality gates, close, and hand off
argument-hint: "[reason]"
---
End the current Beads implementation workflow. Follow the Session Completion protocol in `.beads/AGENTS.md`:

1. **File follow-up beads** — create beads (`bd create`) for anything discovered but not finished. Give each a clear title, description, type, and priority.
2. **Quality gates** — run `go test ./...` and `go build ./cmd/adju`. Report failures and stop if anything is broken.
3. **Update issue status** — close the claimed bead with `bd close <id> --reason="${1:-Completed}"`. Only close if the work is actually complete; otherwise update it with `bd update` describing exactly where it stands.
4. **Report, don't push** — show `git status` and the suggested commands (commit on a `<type>/<bead-id>-<slug>` branch per AGENTS.md, `bd dolt push`), but do not commit or push without my explicit approval.
5. **Hand off** — summarize: changed files, validation results, beads opened/closed, and any blocked steps with the exact command and error.
