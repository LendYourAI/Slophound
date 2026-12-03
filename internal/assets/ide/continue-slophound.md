---
name: Slophound Guardrails
alwaysApply: true
---

# Slophound Repository Guardrails

- Follow `AGENTS.md` and `.agents/skills/` for task claiming, path fences, and verification.
- Respect `allowed_paths`, `protected_paths`, `held_paths`, `max_files`, and `max_changed_lines` in `.slophound.json`.
- Never add `.env` files, secrets, git symlinks, or git submodules.
- Run `slophound check` and the repository test suite before opening or updating a pull request.
