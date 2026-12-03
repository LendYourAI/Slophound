---
name: Slophound Guardrails
alwaysApply: true
---

# Slophound Repository Guardrails

- **4-Lane Proportional Triage:**
  - **Lane 1 (Big/vague 3+ file feature, schema, auth, or API):** Load `shape-plan` (`PLAN.md`), then offer `create-tasks` waves or direct branch work.
  - **Lane 2 (Bug report):** Diagnose read-only and run existing tests first; use Lane 3 + regression test for 1–2 file fixes on an empty board, or `shape-plan` if architectural.
  - **Lane 3 (Small 1–2 file tweak, empty board):** Skip `PLAN.md`/issues; cut `<type>/<slug>` branch if on `main` (or `slophound quick`), load matching stack skill, and run tests + `slophound check --dirty`.
  - **Lane 4 (Active board — `status:ready` issues exist):** Load `task-board-claim` (`slophound status`, `claim`, `context`) and `slice-spec-and-verify`.
- **Path & Hygiene Fences:** Follow `AGENTS.md`, `.agents/skills/`, and `.slophound.json` (`allowed_paths`, `protected_paths`, `held_paths`, `max_files`, `max_changed_lines`); never add `.env` files, secrets, git symlinks (`120000`), or submodules (`160000`).
- **Verify & Blind Review:** Never push/merge directly to `main`. Run repository tests + `slophound check --dirty` (or `--staged`) before opening a PR (`status:needs-review`). Never self-review in the authoring session; wait for an external reviewer or spawn a separate zero-context subagent (`--allow-same-user` + `slophound review-gate`).
