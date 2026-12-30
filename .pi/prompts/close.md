---
description: Finish the current Beads task — file follow-ups, run quality gates, close, and hand off
argument-hint: "[reason]"
---
End the current Beads implementation workflow. Follow the Session Completion protocol in `.beads/AGENTS.md`:

1. **File follow-up beads** — create beads (`bd create`) for anything discovered but not finished. Give each a clear title, description, type, and priority. Block follow-ups on any design work they depend on (`bd dep add`) rather than letting them float.
2. **Quality gates** — run `go test ./...` (with `-race` for new concurrency code), `go vet ./...`, `go build ./cmd/adju`, and the `CGO_ENABLED=0 GOOS=darwin GOARCH=arm64` cross-build. Report failures and stop if anything is broken.
3. **Update issue status** — close the claimed bead with `bd close <id> --reason="${1:-Completed}"`. Only close if the work is actually complete; otherwise update it with `bd update` describing exactly where it stands.
4. **Beads bookkeeping commit** (pre-authorized, do not ask): the feature-branch code commits must already be approved and pushed; then switch to `main`, commit the updated `.beads/issues.jsonl` with a message like `chore: sync beads state (<ids>)`, push `main`, and switch back to the working branch.
5. **Report, don't merge** — show `git status` and the suggested commands (open or update the PR via `/pr`, `bd dolt push`), but do not merge, sync, or push beyond step 4 without my explicit approval.
6. **Hand off** — summarize: changed files, validation results, beads opened/closed, PR state, and any blocked steps with the exact command and error.
