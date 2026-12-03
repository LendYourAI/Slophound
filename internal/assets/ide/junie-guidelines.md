# Slophound Project Guidelines

- **4-Lane Proportional Triage:** Consult `AGENTS.md`, `.agents/skills/`, and `slophound status` (or `.slophound/board.json`):
  - **Lane 1 (Big/vague 3+ file feature, schema, auth, or API):** Load `shape-plan` (`PLAN.md`), then offer `create-tasks` waves or direct branch work.
  - **Lane 2 (Bug report):** Diagnose read-only and run existing tests first; use Lane 3 + regression test for 1–2 file fixes on an empty board, or `shape-plan` if architectural.
  - **Lane 3 (Small 1–2 file tweak, empty board):** Skip `PLAN.md`/issues; cut `<type>/<slug>` branch if on `main` (or `slophound quick`), load matching stack skill, and run tests + `slophound check --dirty`.
  - **Lane 4 (Active board — `status:ready` issues exist):** Load `task-board-claim` (`slophound status`, `claim`, `context`) and `slice-spec-and-verify`.
- **Path & Hygiene Fences:** Check `.slophound.json` (`allowed_paths`, `protected_paths`, `held_paths`, `max_files`, `max_changed_lines`) before editing; keep secrets, `.env` files, git symlinks (`120000`), and git submodules (`160000`) out of the repository.
- **Ship & Blind Review:** Never push/merge directly to `main`. Run repository tests + `slophound check --dirty` (or `--staged`) after the final edit before opening a PR (`status:needs-review`). Never self-review in the authoring session; use an external reviewer or a separate zero-context subagent (`--allow-same-user` + `slophound review-gate`).
