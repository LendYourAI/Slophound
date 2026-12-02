# AGENTS.md — Binding Instructions for Slophound

**Project:** `Slophound` (`https://github.com/LendYourAI/slophound`) — MIT-licensed multi-agent GitHub task board, deterministic diff/path/secret guardrails, stack-pack analyzers, and blind second-AI PR review.

Read this file first in every session. Keep context lean: load **only** the skill and rule documents required for your task.

---

## 1. Core Engineering Non-Negotiables

1. **Zero Node/npm & Portable POSIX Core:**
   - `slophound` MUST contain **zero Node/npm dependencies** (`package.json` and `node_modules/` are banned).
   - Core CLI (`bin/slophound`) and libraries (`lib/*.sh`) use portable **POSIX `sh`** with standard `git`, `gh`, and POSIX utilities (plus a thin `bin/slophound.ps1` launcher for Windows).
   - Optional JSON parsing uses stdlib Python (`python3`/`python` verified with `import json`) or `jq` if installed—never assume `jq` is present.
2. **Zero Hardcoded Product Internals:**
   - Never hardcode `LendYourAi\Modules\*` or repo-specific namespaces in `slophound` source, schemas, templates, or `packs/php-vanilla/`. Parameterize all paths, namespaces, and rules via `.slophound.json` and `guardrails.config.php`.
3. **100% Task-Contract Parity:**
   - `schema/task-contract.v1.json` and `.github/ISSUE_TEMPLATE/task-slice.yml` match `lendyour.ai`'s contract fields (`title`, `objective`, `expected_outcome`, `acceptance_criteria`, `invariants`, `allowed_paths`, `protected_paths`, `held_paths`, `required_checks`, `work_category`, `priority`, `task_dependencies`, `revision`).
4. **Optional Stack Packs (`packs/<stack>/`):**
   - `packs/php-vanilla/` uses zero-dependency PHP (`PhpToken::tokenize()`, compatible with PHP 8.1–8.5) and runs only when enabled in `.slophound.json` or explicitly invoked; non-PHP repositories skip it cleanly.
5. **Shell & Input Safety (`docs/security.md`):**
   - Quote every variable (`"$var"`), pass `--` before dynamic paths/args, parse diffs with `git diff --raw -M -z` (NUL-delimited), reject git symlinks (`120000`) and submodules (`160000`), check both `filename` and `previous_filename` on renames, and NEVER `eval` untrusted PR, issue, or git text.
6. **Clean Code & Copy:**
   - Keep functions small and single-purpose. Comments explain *why*, never commit history narration (`fixed`, `previously`). Zero AI marketing clichés (`unleash`, `supercharge`, `seamless`, `elevate`, `delve`, `leverage`, `robust`, `magic`).
   - Never claim tests or checks passed without running `tests/run.sh` (`bin/check`) after the last edit and inspecting real output. Never push directly to `main` or commit secrets.

---

## 2. Multi-Agent GitHub Workflow (`docs/workflow.md`)

1. **Claim First:** Pick an unassigned `status:ready` issue via `.agents/skills/task-board-claim/SKILL.md` (which runs a zero-cron client-side stale-lease sweep: 3h `status:in-progress`, 6h `status:paused-quota`), assign `@me`, set `status:in-progress`, and create `<type>/<N>-<slug>` from `origin/main`.
2. **Spec -> Build -> Reality Check:** Decompose into 1–4 blocks with explicit preconditions, postconditions, invariants, and failure modes (`.agents/skills/slice-spec-and-verify/SKILL.md`), write deterministic offline tests first, implement cleanly, run `tests/run.sh` (`bin/check`), and open a PR (`Closes #<N>`, filled `## Verification` block, `status:needs-review`).
3. **Independent AI PR Review (`reviewer != author`):** A separate AI session with zero shared context audits the PR via `.agents/skills/independent-pr-review/SKILL.md`, verifies checks empirically, and posts `APPROVE` or `REQUEST_CHANGES` (`--comment` + `status:*` label fallback when sharing the PR author's GitHub login) before human squash-merge to `main`.

---

## 3. Progressive Skill & Doc Routing

| Task / Stage | Skill to Load First | Rule Docs |
|---|---|---|
| Claim, sweep, ping, quota pause, open PR | `.agents/skills/task-board-claim/SKILL.md` | `docs/workflow.md` |
| Decompose invariants & run pre-PR gate | `.agents/skills/slice-spec-and-verify/SKILL.md` | `docs/testing.md`, `docs/architecture.md` |
| Review a `status:needs-review` PR | `.agents/skills/independent-pr-review/SKILL.md` | `docs/workflow.md`, `docs/security.md` |

**Cognitive Personas (`.agents/personas/`, shims in `.claude/agents/`):** `spec-architect`, `principal-craftsman`, `ui-art-director`, `adversarial-breaker`, `reality-checker`.
