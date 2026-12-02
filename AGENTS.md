# AGENTS.md — Binding Instructions for Slophound

**Project:** `Slophound` (`https://github.com/LendYourAI/slophound`) — MIT-licensed pure-Go CLI, GitHub Action, multi-agent GitHub task board, deterministic diff/path/secret/anti-slop guardrails, compiled language packs, and blind second-AI PR review.

Read this file first in every session. Keep context lean: load **only** the skill and rule documents required for your task.

---

## 1. Core Engineering Non-Negotiables

1. **Go 1.21+ Stdlib-Only Core & Zero Node/npm:**
   - Core binary (`cmd/slophound`, `internal/*`, `assets.go`, `go.mod`) uses **Go 1.21+ standard library only**—zero third-party `require` dependencies in `go.mod` (avoid Go 1.22+ language/stdlib additions).
   - `slophound` MUST contain **zero Node/npm dependencies** (`package.json`, `package-lock.json`, `pnpm-lock.yaml`, `yarn.lock`, and `node_modules/` are banned) and **zero `.php` source files** (PHP test fixtures live as `.txt` files under `testdata/` marked `linguist-vendored`).
   - `bin/slophound`, `bin/slophound.ps1`, and `bin/check` are thin repository launchers; `install.sh`, `install.ps1`, and `action.yml` verify SHA256 release checksums and fall back cleanly to Go source builds.
2. **Zero Hardcoded Product Internals:**
   - Never hardcode `LendYourAi\Modules\*` or repo-specific namespaces in `slophound` source, schemas, templates, or `internal/packs/phpvanilla/`. Parameterize all paths, namespaces, and rules via `.slophound.json` and `guardrails.config.php`.
3. **100% Task-Contract Parity:**
   - `schema/task-contract.v1.json` and `templates/github/ISSUE_TEMPLATE/task-slice.yml` match `lendyour.ai`'s contract fields (`title`, `objective`, `expected_outcome`, `acceptance_criteria`, `invariants`, `allowed_paths`, `protected_paths`, `held_paths`, `required_checks`, `work_category`, `priority`, `task_dependencies`, `revision`).
4. **Universal Anti-Slop & Compiled Language Packs (`internal/slop/`, `internal/packs/`):**
   - Universal anti-slop rules (`SLOP-CONFLICT`, `SLOP-STUB`, `SLOP-SILENCE`, `SLOP-TEST-SKIP`, `SLOP-SWALLOW`, `SLOP-DEBUG`, `SLOP-NARRATION`) run on every diff.
   - Built-in Go-native packs (`typescript`, `python`, `go`, `rust`, `php-vanilla`) compile directly into the binary with zero external language runtimes required on the host.
5. **Process, Path & Input Safety (`docs/security.md`):**
   - Execute external tools exclusively via `os/exec.Command(bin, args...)` with `--` before dynamic paths/refs—NEVER invoke `sh -c "$untrusted"` or `eval` on PR, issue, or git text.
   - Parse diffs with `git diff --raw -M -z` (NUL-delimited), reject git symlinks (`120000`) and submodules (`160000`), check both `filename` and `previous_filename` on renames, and confine `sync`/`hook` writes using `os.Lstat` + `filepath.EvalSymlinks`.
6. **Clean Code, LF Hygiene & Copy:**
   - Keep functions small and single-purpose. Comments explain *why*, never commit history narration (`fixed`, `previously`). Zero AI marketing clichés (`unlock`, `unleash`, `supercharge`, `seamless`, `elevate`, `game-changer`, `next-gen`).
   - Enforce LF line endings on `.go`, `.sh`, `.md`, `.yml`, `.yaml`, and `.json` files (`.ps1` uses CRLF per `.gitattributes`).
   - Never claim tests or checks passed without running `go vet ./...`, `go test ./...` (with `-race` where supported), and `./tests/run.sh` (`./bin/check`) after the last edit and inspecting real output. Never push directly to `main` or commit secrets.

---

## 2. Multi-Agent GitHub Workflow (`docs/workflow.md`)

1. **Claim First:** Pick an unassigned `status:ready` issue via `.agents/skills/task-board-claim/SKILL.md` (or `slophound claim`, which runs a zero-cron client-side stale-lease sweep: 3h `status:in-progress`, 6h `status:paused-quota`), assign `@me`, set `status:in-progress`, and create `<type>/<N>-<slug>` from `origin/main`.
2. **Spec -> Build -> Reality Check:** Decompose into 1–4 blocks with explicit preconditions, postconditions, invariants, and failure modes (`.agents/skills/slice-spec-and-verify/SKILL.md`), write deterministic offline tests first, implement cleanly, run `go vet ./...`, `go test -race ./...` (or `-count=1`), and `./tests/run.sh`, and open a PR (`Closes #<N>`, filled `## Verification` block, `status:needs-review`).
3. **Independent AI PR Review (`reviewer != author`):** A separate AI session with zero shared context audits the PR via `.agents/skills/independent-pr-review/SKILL.md` and `slophound review-pack`, verifies checks empirically, and posts `APPROVE` or `REQUEST_CHANGES` (`--comment` + `status:*` label fallback when sharing the PR author's GitHub login) before human squash-merge to `main`.

---

## 3. Progressive Skill & Doc Routing

| Task / Stage | Skill to Load First | Rule Docs |
|---|---|---|
| Claim, sweep, ping, quota pause, open PR | `.agents/skills/task-board-claim/SKILL.md` | `docs/workflow.md` |
| Decompose invariants & run pre-PR gate | `.agents/skills/slice-spec-and-verify/SKILL.md` | `docs/testing.md`, `docs/architecture.md` |
| Review a `status:needs-review` PR | `.agents/skills/independent-pr-review/SKILL.md` | `docs/workflow.md`, `docs/security.md` |

**Cognitive Personas (`.agents/personas/`, shims in `.claude/agents/`):** `spec-architect`, `principal-craftsman`, `ui-art-director`, `adversarial-breaker`, `reality-checker`.
