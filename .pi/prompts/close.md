---
description: Finish a bead — merge its mergeable PR or sync a trivial change on main, update Beads, and clean up
argument-hint: "[reason]"
---

Finish a bead. Invoking this command authorizes merging its PR when on a
feature branch, pushing the beads bookkeeping commit to `main`, and deleting
the feature branch (local and remote). It does not authorize committing
pending work changes, unrelated pushes, or `bd dolt push`.

Determine the path from `git branch --show-current`.

**Common precondition — working tree:** Stop and report, changing nothing, if
there are uncommitted changes other than `.beads/issues.jsonl`. Restore a stray
beads export with `git restore .beads/issues.jsonl` before proceeding — the
beads DB is the source of truth.

## Path A — on `main` (trivial bead change, no feature branch or PR)

This path is for trivial docs/config/prompt bead work committed directly to
`main`:

1. Confirm the bead's work is already committed and pushed on `main`, and that
   no open PR or unmerged feature branch exists for this bead. If not, stop and
   report; never fold pending work into the bookkeeping commit.
2. Run the **Quality gates** below.
3. Run **Update beads on main** below.
4. Run **Commit and push bookkeeping** below.
5. Skip merge and branch cleanup; go to **Hand off**.

## Path B — on a feature branch (normal PR path)

**Preconditions — stop and report, changing nothing, if any fail:**
- Current branch is a feature branch (not `main`); note the branch and its
  tracking bead(s).
- An open PR for this branch into `main` exists and is mergeable (e.g.
  `gh pr view <branch> --json state,mergeable,mergeStateStatus` reports open,
  mergeable, and checks green).
- The PR diff contains no `.beads/issues.jsonl` changes
  (`git diff --name-only origin/main...HEAD -- .beads/issues.jsonl` is empty).
  Beads bookkeeping must never be in a PR; if present, stop and remove it from
  the branch first.

Then, in order:

1. Run the **Quality gates** below.
2. **Move to `main` and merge** — `git switch main && git pull --ff-only origin
   main`, then merge the PR with a merge commit (`gh pr merge <branch>
   --merge`), and `git pull --ff-only origin main` so the merge is local.
3. Run **Update beads on main** below.
4. Run **Commit and push bookkeeping** below.
5. **Clean up the feature branch** — delete the remote branch if it still
   exists (`git push origin --delete <branch>`; report if the remote refuses)
   and delete the local branch with `git branch -d <branch>` (never `-D`). Stay
   on `main`.
6. Go to **Hand off**.

## Quality gates

Run on the current branch (or `main` for Path A) — `go test ./...` (with `-race`
for new concurrency code), `go vet ./...`, `go build ./cmd/adju`, and the
`CGO_ENABLED=0 GOOS=darwin GOARCH=arm64` cross-build. Report failures and stop
without merging, closing beads, or pushing if anything is broken.

## Update beads on main

Only after the merge (Path B) or after confirming work is pushed (Path A):
close completed beads with `bd close <id> --reason="${1:-Completed}"` (only if
the work is actually complete; otherwise `bd update` describing where it
stands), and create follow-ups with `bd create`, linking blockers with
`bd dep add`.

## Commit and push bookkeeping

Pre-authorized, do not ask: refresh with `bd export -o .beads/issues.jsonl`;
confirm only `.beads/issues.jsonl` is changed/staged; commit with a message like
`chore: sync beads state (<ids>)`; then `git push origin main`. If the push is
rejected, run `git pull --rebase origin main` and retry once — never create a
duplicate bookkeeping commit.

## Hand off

Report the path taken, changed files, validation results, merge commit (Path B),
beads created/closed, the bookkeeping commit/push, cleanup status (Path B), and
any blocked step with its exact command and error. Show `git status` and suggest
`bd dolt push` if beads data is unsynced; do not run it without approval.
