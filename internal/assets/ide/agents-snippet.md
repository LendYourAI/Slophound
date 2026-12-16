## Slophound Adaptive Workflow

Triage every request proportionally across four lanes (check `slophound status` or `.slophound/board.json` when unsure):

1. **Lane 1 — Big or vague feature (3+ files, schema, auth, or API):** Auto-load `shape-plan` first (silent repo recon, 3–5 `(Recommended)` plain-English questions, write `PLAN.md`), then offer parallel task waves (`create-tasks`) or direct branch work.
2. **Lane 2 — Bug report:** Diagnose read-only first (inspect code and run existing tests read-only before planning or claiming). Take the Lane 3 fast-path + a regression test for a 1–2 file fix on an empty board, or `shape-plan` if architectural.
3. **Lane 3 — Small scoped tweak (1–2 files, empty board):** Skip `PLAN.md` and issue ceremony. Cut a `<type>/<slug>` branch if on `main` (or run `slophound quick` for board tracking), load the matching stack skill, edit inside `allowed_paths`, and run tests + `slophound check --dirty`.
4. **Lane 4 — Active task board (`status:ready` issues exist or user asks for next/issue work):** Load `task-board-claim` (`slophound status`, `claim`, `context`) and `slice-spec-and-verify`; `claim` and `sweep` auto-promote closed-dependency waves.

### Token Efficiency & Shared Memory
- Use `context_compile` / `memory_for_paths` (or `slophound context --paths ...`) before crawling files, run builds/tests via `run_compressed` / `slophound run -- <cmd>`, and keep shared rules in `.slophound/memory/`.

### Guardrails & Shipping
- **Path & Hygiene Fences:** Keep edits inside `.slophound.json` `allowed_paths`; treat `protected_paths` and `held_paths` as read-only unless explicitly scoped. Never commit `.env` files, credentials, git symlinks (`120000`), or submodules (`160000`).
- **Verify & Ship:** Never push or merge directly to `main`. Run the repo test suite and `slophound check --dirty` (or `--staged`) after your final edit, then open a PR (`status:needs-review`).
- **Independent Review:** Never run `independent-pr-review` in the authoring session (`reviewer != author`). Wait for an external reviewer, or in solo repos spawn a separate zero-context reviewer subagent (`slophound review-pack <PR> --allow-same-user` + `slophound review submit` + `slophound review-gate`).
