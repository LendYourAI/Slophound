---
name: shape-plan
description: Use when planning a big or vague feature, designing schema, auth, or API changes, or shaping a concise PLAN.md before coding or creating tasks.
---

# Shape a Clean `PLAN.md` (Planning Only)

> Prerequisite: `slophound` CLI installed (`slophound doctor` checks readiness).

Strictly shape `PLAN.md` (or `docs/plans/<slug>.md` if requested). **NEVER** create GitHub issues or slices here—leave task creation to `create-tasks` after plan approval.

## 1. Silent Repo Recon First
Before asking a single question:
1. Run `slophound doctor --format json` (inside `repo_dir`) and inspect top-level manifests (`go.mod`, `package.json`, `composer.json`, `pyproject.toml`, `Cargo.toml`) and key directories.
2. Learn stack, auth/DB patterns, existing conventions, and test commands from the repo itself. **Never ask the user anything the codebase already answers.**

## 2. 6-Point Completeness Check
Ensure the plan explicitly resolves all six points:
1. **Goal & User Outcome:** Who needs what and why.
2. **Explicit Non-Goals (v1 Cuts):** What stays out of scope right now.
3. **Data & State Changes:** Schema, migrations, indexes, backfills, config, or file formats.
4. **Interfaces & Touchpoints:** CLI commands, API routes, UI pages, or skills.
5. **Edge, Failure & Security Cases:** Auth/permissions, empty/error states, backward-compatible migrations, recovery paths.
6. **Verification Commands:** Exact commands that prove done (repo test suite, `slophound check`, etc.).

## 3. Plain-English Interview (Only When Gaps Exist)
- Skip straight to Step 4 if no material ambiguity remains.
- Otherwise, ask **at most 3–5 short, plain-English questions in one message** (zero jargon dumps).
- Put a sensible **`(Recommended)`** option first on every question with a one-clause rationale so replying *"defaults"* or *"2B, rest recommended"* resolves all questions cleanly.
- If the plan touches persistent state or a database, include a question covering **schema migration, backfill, and rollback/backward-compatibility** strategy.
- For UI or website redesigns, structure the plan into visual waves (**Tokens & typography -> Layout shell -> Per-section/page slices -> Interactive states**) with explicit viewport & browser verification gates.
- Proactively propose sane defaults for common blind spots (permissions, empty/error states, and v1 scope cuts).

## 4. Write `PLAN.md` & Stop
1. Write/update a crisp `PLAN.md` covering the 6 points with zero filler.
2. Summarize the key choices in 3–5 short bullets.
3. Ask: *"Does this plan look right, or want anything adjusted before we slice it into tasks (`create-tasks`)?"* and wait for confirmation.
