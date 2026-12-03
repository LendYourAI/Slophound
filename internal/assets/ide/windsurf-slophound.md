# Slophound Repository Guardrails

- Read `AGENTS.md` and `.slophound.json` before modifying files to verify `allowed_paths`, `protected_paths`, and `held_paths`.
- Claim an unassigned `status:ready` issue (`slophound claim <N>`) or start a quick task (`slophound quick`) before editing code.
- Never modify files under `protected_paths` or `held_paths` unless the active task contract explicitly authorizes them.
- Never introduce `.env` files, credentials, git symlinks, or git submodules in source or config files.
- Run `slophound check` (and the repository test suite) after your last edit before opening or updating a pull request.
