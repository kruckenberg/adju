# Architecture (Living Sketch)

> **Note for agents:** This is a rough mental model, not a frozen spec.
> Accepted ADRs in `docs/adr/` and the relevant spec in `docs/specs/` govern
> implementation. Treat future stages below as non-binding context—do not
> pre-build plugin systems, schemas, or abstractions before a spec asks for
> them.

`adju` is conceived around a **headless pipeline + structured artifact +
local inspection UI**:

```text
  [Local Repo / Git] ──┐
  [Future Contexts]  ──┼──▶ [Step / DAG Runner] ──▶ [Versioned JSON]
                       │                                   │
                       ▼                                   ▼
                 [SQLite Cache]                 [Loopback UI / CLI]
```

## Big Picture

Automated and agentic review tools tend to evaluate code locally, focusing on
verifiable defects (bugs, syntax, style). `adju` focuses on the complement:
making it faster and cheaper for a human to make judgments that agents are weak
at.

Specifically, a raw diff hides what matters most for those judgments:
- **System fit:** how a local change interacts with the wider architecture,
  boundaries, and existing conventions.
- **Problem & solution fit:** whether the change addresses a real problem and
  how it compares to plausible alternatives.
- **Tradeoffs & abstractions:** what complexity, coupling, or debt is being
  introduced—and whether the risk is acceptable.

The goal is to re-frame a proposed change to help human reviewers make those
judgments.
