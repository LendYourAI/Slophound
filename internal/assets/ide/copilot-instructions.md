# Slophound Guardrail Instructions

Follow these repository rules on every change:

1. Respect the path boundaries configured in `.slophound.json` (`allowed_paths`, `protected_paths`, `held_paths`), `max_files`, and `max_changed_lines`.
2. Never add `.env` files, private keys, API tokens, git symlinks, submodules, or Node/npm manifests (`package.json`, `node_modules/`).
3. Run `slophound check` (or `slophound check --staged` for staged edits) after making changes and resolve all reported findings before submitting a pull request.
