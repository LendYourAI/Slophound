## Slophound Task & Guardrail Workflow

- **Plan & Slice First:** Use `shape-plan` (`PLAN.md`) then `create-tasks` (`slophound plan check/preview/apply`) to turn ideas into parallel `status:ready`/`status:blocked` issue waves.
- **Claim First:** Claim an unassigned `status:ready` issue (`slophound claim <N>`) before editing code; `claim`, `sweep`, and `plan unblock` auto-promote closed-dep waves.
- **Path Fences:** Keep changes inside `.slophound.json` `allowed_paths`; treat `protected_paths` and `held_paths` as read-only unless explicitly scoped.
- **Verify Locally:** Run `slophound check` (and the repository test suite) after your last edit before moving to `status:needs-review`.
- **Independent Review:** Never review or approve your own PR; wait for an independent reviewer (`reviewer != author`) and `slophound review-gate`.
