# Slophound Repository Guardrails

1. **Triage proportionally across 4 lanes** (check `slophound status` or `.slophound/board.json` if unsure):
   - **Lane 1 (Big/vague 3+ file feature, schema, auth, or API):** Load `shape-plan` (`PLAN.md`), then offer `create-tasks` waves or direct branch work.
   - **Lane 2 (Bug report):** Inspect code and run existing tests read-only first; use Lane 3 + regression test for 1–2 file fixes on an empty board, or `shape-plan` if architectural.
   - **Lane 3 (Small 1–2 file tweak, empty board):** Skip `PLAN.md`/issues; cut `<type>/<slug>` branch if on `main` (or `slophound quick`), load matching stack skill, and verify with tests + `slophound check --dirty`.
   - **Lane 4 (Active board — `status:ready` issues exist):** Load `task-board-claim` (`slophound status`, `claim`, `context`) and `slice-spec-and-verify`.
2. **Respect `.slophound.json` boundaries:** Read `AGENTS.md` and `.slophound.json` (`allowed_paths`, `protected_paths`, `held_paths`, `max_files`, `max_changed_lines`) before modifying files.
3. **Zero forbidden artifacts:** Never commit `.env` files, private keys, API tokens, git symlinks (`120000`), or git submodules (`160000`).
4. **Ship & blind review:** Never push/merge directly to `main`. Run tests + `slophound check --dirty` (or `--staged`) before opening a PR (`status:needs-review`), and never self-review in the authoring session (use an external reviewer or a separate zero-context subagent with `--allow-same-user` + `slophound review-gate`).
