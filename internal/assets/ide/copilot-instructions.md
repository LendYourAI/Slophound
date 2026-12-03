# Slophound Guardrail Instructions

Follow these proportional workflow and repository rules on every change:

1. **Triage across 4 lanes** (check `slophound status` or `.slophound/board.json` when unsure):
   - **Big/vague feature (3+ files, schema, auth, API):** Load `shape-plan` (`PLAN.md`), then offer `create-tasks` waves or direct branch work.
   - **Bug report:** Run read-only diagnosis and existing tests first; take Lane 3 + regression test for 1–2 file fixes on an empty board, or `shape-plan` if architectural.
   - **Small 1–2 file tweak (empty board):** Skip `PLAN.md`/issues; cut `<type>/<slug>` branch if on `main` (or `slophound quick`), load matching stack skill, and verify with tests + `slophound check --dirty`.
   - **Active task board (`status:ready` issues exist):** Load `task-board-claim` (`slophound status`, `claim`, `context`) and `slice-spec-and-verify`.
2. **Respect `.slophound.json` boundaries:** Stay inside `allowed_paths`, treat `protected_paths` and `held_paths` as read-only unless explicitly scoped, and respect `max_files` / `max_changed_lines`.
3. **Zero forbidden artifacts:** Never add `.env` files, private keys, API tokens, git symlinks (`120000`), or git submodules (`160000`).
4. **Ship & blind review:** Never push/merge directly to `main`. Run repository tests + `slophound check --dirty` (or `--staged`) after the final edit, open a PR (`status:needs-review`), and never self-review in the authoring session (wait for an external reviewer or spawn a separate zero-context subagent with `--allow-same-user` + `slophound review-gate`).
