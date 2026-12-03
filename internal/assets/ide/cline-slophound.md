# Slophound Repository Guardrails

1. Read `AGENTS.md` and `.slophound.json` before modifying files to confirm `allowed_paths`, `protected_paths`, and `held_paths`.
2. Claim an unassigned `status:ready` issue (`slophound claim <N>`) before editing code; keep changes scoped to the active task contract.
3. Never commit `.env` files, private keys, API tokens, git symlinks, or git submodules.
4. Run `slophound check` (or `slophound check --staged` before committing) and verify zero findings before submitting a pull request.
