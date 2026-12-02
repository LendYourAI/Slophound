## Slophound Task & Guardrail Workflow

- **Claim First:** Claim an unassigned `status:ready` issue (`status:in-progress`, 3h lease) and branch from `origin/main` before editing code.
- **Path Fences:** Keep all changes inside `.slophound.json` `allowed_paths`; treat `protected_paths` and `held_paths` as read-only unless explicitly scoped.
- **Verify Locally:** Run `slophound check` (and the repository test suite) after your last edit before moving to `status:needs-review`.
- **Independent Review:** Never review or approve your own PR; wait for an independent reviewer (`reviewer != author`).
