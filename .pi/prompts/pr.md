---
description: Open a PR for the current feature branch using the repo's standard format
argument-hint: "[focus]"
---

Open a pull request for the current feature branch to `main`, following the
repo's standard format (described below). Invoking this command authorizes
pushing the branch and opening the PR; it does not authorize merging.

**Guardrail — no beads bookkeeping in the PR:** Never stage or commit
`.beads/issues.jsonl` on the feature branch. Before committing, pushing, or
opening the PR, verify `git diff --name-only origin/main...HEAD --
.beads/issues.jsonl` is empty. If it is dirty in the working tree, restore it
(`git restore .beads/issues.jsonl`) rather than committing it; if it is already
in branch commits, remove it from the branch before pushing/opening. Beads
bookkeeping commits go straight to `main` via `/close`, never in a PR diff.

- **Title:** `<type>(<scope>): <summary>` — lowercase, imperative mood (e.g.
`feat(store): sqlite open with pragmas and migration runner`).
- **Body — three sections:**
  - `## Summary` — one or two plain-language paragraphs: what this adds and why
  it matters, then a bullet list of the concrete changes, each bullet starting
  with a path or component name. Reference the tracking bead (e.g. `Part of
  adju-l6l.2.`) when one exists.
  - `## Validation` — the gates actually run and their pass state. Use the repo
  gates: `go test ./...`, `go vet ./...`, `go build ./cmd/adju`, `CGO_ENABLED=0
  GOOS=darwin GOARCH=arm64 go build ./cmd/adju`.
  - `## Decisions` — one bold-lead bullet per decision a reviewer should weigh
  in on, stating what was chosen and, where relevant, what was rejected and why.

Keep the language plain and the whole thing concise. `$1`
