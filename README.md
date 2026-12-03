<div align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/slophound-logo.svg">
    <source media="(prefers-color-scheme: light)" srcset="docs/assets/slophound-logo-light.svg">
    <img alt="Slophound" src="docs/assets/slophound-logo.svg" width="128">
  </picture>

  <h1>Slophound</h1>

  <p><strong>Keep AI slop out of <code>main</code>.</strong></p>

  <p>Deterministic diff guardrails, multi-agent GitHub task leases, and blind second-AI PR review in a single zero-dependency binary.</p>

  <p>
    <a href="#adopt-in-60-seconds">Quickstart</a> &middot;
    <a href="#how-it-works">How It Works</a> &middot;
    <a href="#what-slophound-check-catches-in-50ms">What It Catches</a> &middot;
    <a href="#built-in-language-packs">Language Packs</a> &middot;
    <a href="#multi-agent-task-board--self-healing-leases">Multi-Agent Board</a> &middot;
    <a href="#cli-and-configuration-reference">CLI Reference</a>
  </p>
</div>

---

AI coding agents move fast and silence failures quietly. Left unsupervised, an agent weakens `tsconfig.json`, adds `@ts-ignore` or `.skip()`, drifts across unrelated modules, or approves its own broken diff. **Slophound** sits between coding agents and `main`—running deterministic diff, AST, secret, and config-tamper guardrails in milliseconds, exposing native `slophound mcp` tools and Claude Code `Stop` hooks, coordinating parallel leases on GitHub Issues, and enforcing bounded 3-round independent PR review before merge.

| Without Slophound | With Slophound v0.4.0 |
|---|---|
| Agents silence types/tests (`@ts-ignore`, `.skip()`, `"strict": false`, empty `catch`) | Caught in milliseconds (`SLOP-SILENCE`, `SLOP-TEST-SKIP`, `SLOP-CONFIG-WEAKEN`, multi-line `SLOP-SWALLOW`) |
| Single-line regexes miss multi-line Go/Python/Rust bugs and GitHub Actions injection | `go/parser` + `go/ast` checks (`GO-*`), balanced call windows (`PY-*`, `RS-*`), `sql-migrations`, and `github-actions` |
| Agents forget to run checks before finishing a turn | Native `slophound mcp` stdio server plus `slophound hook install --claude --cursor` (`Stop` + `PreToolUse` hooks) |
| Parallel agents collide on issues and leave abandoned claims | Self-healing GitHub Issue leases (`3h` active, `6h` quota pause) swept client-side on every `claim` |
| Dropped `[MINOR]` findings or infinite review ping-pong | Strict `[DEFECT]` vs tracked `[NIT]` rules, case-resilient XML diff fencing, and `slophound review-gate` (max 3 rounds -> `status:blocked-human`) |

## How It Works

```mermaid
flowchart LR
    A["GitHub Issue Contract"] --> B["slophound claim (3h Lease + Sweep)"]
    B --> C["Agent Codes Inside Path Fence (MCP + Hooks)"]
    C --> D["slophound check (<50ms AST + Config + Stack Gate)"]
    D --> E["3-Round Blind Review (author != reviewer)"]
    E --> F["slophound review-gate + Squash Merge"]
```

## Engine Architecture

```mermaid
flowchart TD
    CLI["CLI & Stdio MCP Server (slophound mcp)"] --> CFG[".slophound.json + Monorepo Stack Detector"]
    Hooks["Git Pre-Commit/Push + Claude Stop Hooks (.claude/settings.json)"] --> CLI
    CFG --> Diff["NUL-Safe Diff, Rename & Path Fence"]
    CFG --> Sec["Secrets & Config-Tamper Engine (SLOP-CONFIG-WEAKEN)"]
    CFG --> Packs["7 Go-Native Packs (TS, Py, Go AST, Rust, PHP, SQL, GHA)"]
    Diff --> Gate["PR Meta + Visual Proof + slophound review-gate"]
    Sec --> Gate
    Packs --> Gate
```

## What `slophound check` Catches in `<50ms`

```text
$ slophound check --staged
[SLOP-SILENCE]        src/auth/session.ts:18 — @ts-ignore added without justification
[SLOP-CONFIG-WEAKEN]  tsconfig.json:4 — weakening TypeScript compiler check ("strict": false)
[protected-path]      .github/workflows/ci.yml — protected_paths (.github/workflows/**): path .github/workflows/ci.yml requires protected-path approval
[GHA-SCRIPT-INJECT]   .github/workflows/ci.yml:14 — untrusted GitHub context interpolated directly inside run:; bind via env: first
[GO-SQL-SPRINTF]      internal/store/user.go:22 — dynamic SQL constructed with fmt.Sprintf/concatenation; use bound parameters ($1)

slophound check: FAIL | files=4 (+29/-3) | stacks=github-actions,go,typescript | findings=5 | 14ms
```

## Adopt in 60 Seconds

### Option A: GitHub Action Only (Zero Local Install — 6 Lines of YAML)

Add `.github/workflows/slophound.yml` to enforce path, secret, anti-slop, and auto-detected language-pack checks on every pull request:

```yaml
on: [pull_request]
jobs:
  slophound:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
        with: { fetch-depth: 0 }
      - uses: LendYourAI/slophound@v0
```

### Option B: Local CLI + Git Hooks, Claude/Cursor & Native MCP

Install the single zero-dependency binary (`install.sh` / `install.ps1` verify SHA256 release checksums and fall back to `go install` if needed):

**Linux / macOS:**

```sh
curl -fsSL https://raw.githubusercontent.com/LendYourAI/slophound/main/install.sh | sh
```

**Windows (PowerShell):**

```powershell
irm https://raw.githubusercontent.com/LendYourAI/slophound/main/install.ps1 | iex
```

**Go 1.21+ Toolchain:**

```sh
go install github.com/LendYourAI/slophound/cmd/slophound@latest
```

**Homebrew / Scoop & Self-Update:**

Each GitHub Release publishes a verified Homebrew formula (`slophound.rb` for macOS/Linux) and Scoop manifest (`slophound.json` for Windows). Keep existing installs and repo manifests current with:

```sh
slophound upgrade --check
slophound upgrade --sync
```

Initialize governance rules, install git hooks plus Claude Code (`PreToolUse`/`Stop` + `.mcp.json`) and Cursor (`.cursor/mcp.json`) integration, and verify readiness:

```sh
slophound init
slophound hook install --git --claude --cursor
slophound doctor
slophound check
```

Or launch the built-in stdio JSON-RPC 2.0 MCP server directly from any MCP client (`slophound_check`, `slophound_context`, `slophound_status`, `slophound_doctor`, `slophound_review_pack`, `slophound_review_gate`, `slophound_plan_check`, `slophound_plan_preview`):

```sh
slophound mcp
```

### Option C: Paste One Prompt Into Your Coding Agent

Drop these three lines into Claude Code, Cursor, Codex, or Antigravity instructions:

```text
Before editing files, run `slophound claim <issue>` (or read the task contract) and stay strictly inside `allowed_paths`.
After changes, run `slophound check --staged` and `slophound verify check` until zero findings remain; never weaken configs or add `@ts-ignore`, `.skip()`, or empty catches.
When opening the PR, fill `## Summary`, `## Verification`, and UI `Screenshots:` if touched, then converge through bounded 3-round blind review (`slophound review-gate <pr>`).
```

## From Rough Idea to Parallel Agent Waves

Slophound v0.4.0 separates high-level planning from task slicing into two compact, budget-capped skills (`shape-plan` and `create-tasks`) paired with deterministic DAG compilation, local or GitHub boards, and compact resume context:

1. **Shape `PLAN.md` (`shape-plan` skill):** Inspects the repository silently first (`slophound doctor --format json` and manifests), asks at most 3–5 plain-English questions with sensible `(Recommended)` defaults when gaps exist, and writes a crisp `PLAN.md` without creating premature tickets.
2. **Slice and Validate (`create-tasks` + `slophound plan`):** Scaffold a valid manifest with `slophound plan init`, then turn an approved `PLAN.md` into `slices.json` (`schema/plan-manifest.v1.json`) keeping code and tests together (`3–12` files / `150–600` LOC). `slophound plan check` blocks cycles (`PLAN-CYCLE`), oversized slices (`PLAN-TOO-LARGE`), and transitive parallel `allowed_paths` overlaps (`PLAN-WAVE-COLLISION`), while `slophound plan preview` renders the wave schedule and Mermaid DAG.
3. **Publish, Resume & Auto-Advance Waves:** `slophound plan apply` creates Wave 0 issues as `status:ready` and downstream waves as `status:blocked` with symbolic dependencies rewritten to real `#<issue>` numbers (or pass `--local` to run against `.slophound/board.json` offline and promote later via `slophound board export-github`). As prerequisite issues close, `slophound sweep`, `slophound claim`, and `slophound plan unblock` automatically promote eligible downstream slices to `status:ready`. Run `slophound context` for a `<350`-token resume briefing on the active branch and task, or check `Next:` hints from bare `slophound`, `slophound status`, or `slophound doctor`.

```sh
slophound plan init
slophound plan check slices.json
slophound plan preview slices.json --format markdown
slophound plan apply slices.json --dry-run
slophound plan unblock
slophound context
```

## Built-In Language Packs

Every language and surface pack is compiled directly into the Go binary—no Python, Node, Rust, or PHP runtime is required on the host. `slophound check` detects stacks across repository roots and monorepo directories (`apps/*`, `packages/*`, `services/*`, `crates/*`, `backend`, `frontend`) and loads matching `<stack>` skills during `init` and `sync`.

| Pack | Auto-Detection Triggers | Top Deterministic Checks |
|---|---|---|
| **Universal** (`always on`) | Runs on every diff | `SLOP-CONFLICT`, `SLOP-STUB`, `SLOP-SILENCE`, `SLOP-TEST-SKIP`, multi-line `SLOP-SWALLOW`, `SLOP-DEBUG`, `SLOP-NARRATION`, `SLOP-CONFIG-WEAKEN`, NUL-safe path/symlink/rename gates, credential & private-key scanning, optional `no_node`, `custom_rules` |
| **TypeScript / JavaScript** (`typescript`) | `tsconfig.json` or `package.json` | `TS-UNPINNED-DEP` (`*` / `latest` in dependencies), `TS-PUBLIC-SECRET` (`NEXT_PUBLIC_` / `VITE_` / `REACT_APP_` secrets), `TS-ANY`, `TS-EVAL`, `TS-DANGEROUS-HTML` (requires inline sanitizer) |
| **Python** (`python`) | `pyproject.toml`, `setup.py`, or `requirements.txt` | `PY-SHELL-INJECT` (multi-line `subprocess.*(..., shell=True)`), `PY-UNSAFE-EVAL` (`eval`, `exec`, `pickle.loads`, multi-line `yaml.load` without `SafeLoader`), `PY-MUTABLE-DEFAULT`, `PY-WILDCARD-IMPORT`, `PY-FSTRING-SQL` |
| **Go** (`go`) | `go.mod` | AST-verified (`go/parser` + `go/ast`) function-scoped checks: `GO-SQL-SPRINTF`, `GO-PROD-PANIC`, `GO-TODO-CONTEXT`, `GO-DEFAULT-HTTP` |
| **Rust** (`rust`) | `Cargo.toml` | `RS-UNWRAP` (`.unwrap()` in production `src/`), `RS-PLACEHOLDER` (`todo`, `unimplemented`, `dbg` macros), single/multi-line `RS-UNSAFE-SAFETY` (`unsafe` missing `// SAFETY:`) |
| **PHP (Zero-Framework / Modular Monolith)** (`php-vanilla`) | `composer.json` + (`guardrails.config.php`, `src/Modules/`, or `src/Kernel/`) | 21 Go-native lexer checks: `Domain/` zero I/O, SQL restricted to `Data/`, cross-module contracts, `declare(strict_types=1)`, bound SQL, template escaping, CSS tokens, forward-only migrations |
| **SQL Migrations & Queries** (`sql-migrations`, `sql`) | `.sql` under `migrations/`, `db/migrations/`, `sql/migrations/`, `prisma/migrations/` | `SQL-MIGRATION-IMMUTABLE` (forward-only migrations; blocks modify/delete/rename), `SQL-DESTRUCTIVE-DDL` (`DROP`/`TRUNCATE`), `SQL-SELECT-STAR`, `SQL-OFFSET-PAGINATION` |
| **GitHub Actions** (`github-actions`, `gha`) | `.github/workflows/*.yml\|yaml` | `GHA-SCRIPT-INJECT` (`${{ github.event.* }}` inside `run:`), `GHA-PR-TARGET` (`pull_request_target` + head checkout), optional `GHA-UNPINNED-ACTION` (`require_sha_pins`) |

## Multi-Agent Task Board & Self-Healing Leases

```mermaid
stateDiagram-v2
    [*] --> blocked: downstream wave
    [*] --> ready: Wave 0 root
    blocked: status:blocked (open prereqs)
    ready: status:ready
    in_progress: status:in-progress (3h TTL)
    paused_quota: status:paused-quota (6h hold)
    needs_review: status:needs-review
    changes_requested: status:changes-requested
    approved: status:approved
    blocked_human: status:blocked-human (Round 3 escalation)
    done: main (status:done)

    blocked --> ready: prereqs closed (auto-unblock)
    ready --> in_progress: claim + sweep
    in_progress --> ready: 3h lease expired
    in_progress --> paused_quota: pause (5h quota cap)
    paused_quota --> in_progress: claim --resume
    paused_quota --> ready: 6h hold expired
    in_progress --> needs_review: check + pr-meta pass
    needs_review --> changes_requested: DEFECT found (rounds 1..2)
    changes_requested --> in_progress: fix + push
    needs_review --> approved: 0 DEFECTs (round <= 3)
    needs_review --> blocked_human: round 3 circuit breaker
    approved --> done: review-gate PASS + merge
    done --> [*]
```

- **Zero servers and zero GitHub Actions cron jobs:** Every `slophound claim` runs a client-side `sweep` of `status:in-progress` and `status:paused-quota` issues first.
- **Dual-signal heartbeat math:** Active leases stay alive via either the latest `Claimed-By:` / `/ping` / `Status: status:paused-quota` issue comment or the newest tip commit across remote `*/<N>-*` branches (`gh api --paginate`).
- **Bounded 3-round review convergence:** Reviewers classify every item as either blocking `[DEFECT]` (`BUG`, `SECURITY`, `SPEC-DRIFT`, `TEST-GAP`) or tracked optional `[NIT]` (capped at 3). Round 2+ is scope-locked against churn, `slophound review submit <pr> --body-file <file>` validates the review body, posts the GitHub review, and syncs labels in one call, any `[DEFECT]` remaining after Round 3 trips `status:blocked-human` (`CIRCUIT-BREAKER`), and `slophound review-gate <pr>` blocks merge if `Checked Head` is stale or any `[NIT]` lacks a `Tracked-In: #N` link.

## CLI and Configuration Reference

Exit codes across all commands: `0` pass, `1` guardrail or validation failure, `2` usage, configuration, or runtime error.

<details>
<summary><strong>Full CLI Command &amp; Flag Reference</strong></summary>

| Command | Usage &amp; Options | Purpose |
|---|---|---|
| `init` | `slophound init [--agents auto\|all\|claude,cursor,codex,copilot] [--force] [--no-labels] [--pack <name>] [target-dir]` | Install canonical `.agents/` skills & personas, stack skills, IDE rule snippets, `.github/` templates, `CODEOWNERS`, `.slophound.json`, and `status:*` labels. |
| `sweep` | `slophound sweep [--now <ISO8601>] [--dry-run] [--repo <owner/repo>]` | Expire stale `status:in-progress` (`3h` TTL) and `status:paused-quota` (`6h` TTL) claims back to `status:ready` and promote closed-dependency `status:blocked` waves. |
| `claim` | `slophound claim <N> [--type feat] [--slug <slug>] [--agent <name>] [--base main] [--no-sweep] [--resume] [--now <ISO8601>] [--repo <owner/repo>]` | Run `sweep` and wave unblock, confirm `<N>` is unassigned and `status:ready`, assign `@me`, post `Claimed-By:`, and create or resume `<type>/<N>-<slug>`. |
| `ping` | `slophound ping <N> [--repo <owner/repo>] [--] [note...]` | Post a `/ping` heartbeat comment to extend the active lease on `<N>`. |
| `pause` | `slophound pause <N> --completed <text> --next <text> --verification <text> [--pr <number>] [--branch <name>] [--now <ISO8601>] [--repo <owner/repo>]` | Transition `<N>` to `status:paused-quota` (`6h` hold) with structured WIP handoff notes. |
| `status` | `slophound status [--local] [--repo <owner/repo>] [--format text\|json] [--now <ISO8601>]` | Display open task-board issues (including `status:blocked`), remaining lease TTLs, PRs in review, and a contextual `Next:` hint. |
| `board` | `slophound board <done\|export-github\|status\|claim\|ping\|pause\|sweep> [--local] ...` | Manage zero-daemon `.slophound/board.json` tasks offline (`--local` / `done`) and promote them to GitHub Issues via `export-github`. |
| `check` | `slophound check [--repo-dir <dir>] [--staged] [--base <ref>] [--head <ref>] [--range <base..head>] [--skip-paths] [--skip-secrets] [--skip-slop] [--skip-packs] [--pack <name>] [--allowed <glob>] [--protected <glob>] [--held <glob>] [--max-files <N>] [--max-changed-lines <N>] [--format text\|json\|github]` | Run diff, path/symlink/rename, `no_node`, `min_version`, secret, universal anti-slop, `SLOP-CONFIG-WEAKEN`, `custom_rules`, and stack-pack guardrails. |
| `context` | `slophound context [--repo-dir <dir>] [--format text\|json]` | Print a concise (`<350`-token) session-resume briefing for the current branch, active task fence, git state, and next action. |
| `pr-meta` | `slophound pr-meta --title <title> --branch <branch> [--body-file <file> \| --body <text>] [--base <ref>] [--head <ref>] [--range <range>] [--repo-dir <dir>]` | Validate branch name, conventional title, issue link, `## Summary`, `## Verification`, `ui_paths` visual proof (`require_ui_evidence`), and `CODEOWNERS` notices. |
| `review` | `slophound review <pack\|submit\|gate> ...` | Run blind PR review workflows: `pack`, `submit` (validates body, posts review, syncs labels, enforces gate), and `gate`. |
| `review-pack` | `slophound review-pack <pr-number> [--repo <owner/repo>] [--repo-dir <dir>] [--out <file>] [--allow-same-user]` | Generate a prompt-injection-fenced blind PR review dossier enforcing separate reviewer and author identity. |
| `review-gate` | `slophound review-gate <pr-number> [--repo <owner/repo>] [--max-rounds 3] [--format text\|json]` | Enforce `Checked Head == headRefOid`, `APPROVE` verdict, `0` `[DEFECT]`s, tracked `[NIT]`s (`Tracked-In: #N`), and bounded `<= 3` rounds (`CIRCUIT-BREAKER`). |
| `mcp` | `slophound mcp [--repo-dir <dir>]` | Start the zero-dependency stdio JSON-RPC 2.0 MCP server exposing check, context, status, doctor, review-pack, review-gate, plan-check, and plan-preview tools. |
| `contract` | `slophound contract <parse\|validate> <file-or-dash> [--title <title>] [--id <id>] [--out <json>] [--dag <dir-or-json>] [--repo-dir <dir>] [--protected <glob>]` | Parse Issue Form Markdown or JSON task contracts, reject `allowed_paths`/`protected_paths` overlaps, and detect dependency DAG cycles. |
| `plan` | `slophound plan <init\|check\|preview\|apply\|unblock> [<slices.json>] [--local] [--dry-run] [--allow-collisions] [--repo <owner/repo>] [--repo-dir <dir>] [--out-map <file>] [--format text\|markdown\|json]` | Scaffold starter `slices.json` (`init`), validate plan manifests, detect `PLAN-WAVE-COLLISION`, preview Mermaid wave DAGs, create `status:ready`/`status:blocked` issues, and promote closed-dependency waves. |
| `verify` | `slophound verify <init\|record\|check> [--ledger <file>] [--contract <file>] [--title <title>] [--block <name>] ...` | Maintain `.slophound-ledger.json` mapping the six formal block properties and invariants to passing tests. |
| `hook` | `slophound hook <install\|uninstall\|status> [--repo-dir <dir>] [--git] [--claude] [--cursor] [--format text\|json]` | Install, uninstall, or inspect managed git hooks plus symlink-confined Claude Code (`Stop`/`PreToolUse` + `.mcp.json`) and Cursor (`.cursor/mcp.json`) configs. |
| `sync` | `slophound sync [--dry-run] [--pack <name>] [--force] [--] <target-repo>` | Sync embedded canonical `.agents/` skills & personas, `.claude/agents/` shims, `.github/` templates, and symmetric `packs/<stack>/skills/*` into `<target-repo>`. |
| `doctor` | `slophound doctor [--repo-dir <dir>] [--format text\|json]` | Verify `git`, `gh auth status`, `.slophound.json`, `min_version`, `.agents/.slophound-manifest.json` drift, detected stack packs, git hooks, IDE rules, Claude hooks, MCP config, and `Next:` guidance. |
| `upgrade` | `slophound upgrade [--version <tag\|latest>] [--check] [--sync] [--repo-dir <dir>]` | Alias `self-update`. Download release checksums & archive over HTTPS, verify SHA256 before extraction, replace binary atomically, and optionally run `sync`. |
| `version` / `help` | `slophound version` (`-V`, `--version`), `slophound help` (`-h`, `--help`) | Print CLI version (`0.4.0`) or command help. |

</details>

<details>
<summary><strong>.slophound.json Configuration Reference</strong></summary>

Created by `slophound init` in the repository root (optional; `slophound check` uses sensible defaults if absent):

```json
{
  "version": 1,
  "min_version": "0.4.0",
  "board_mode": "auto",
  "packs": ["typescript", "python"],
  "lease_ttl_hours": 3,
  "quota_pause_ttl_hours": 6,
  "max_files": 40,
  "max_changed_lines": 1200,
  "allowed_paths": ["src/**", "tests/**"],
  "protected_paths": [
    ".github/workflows/**",
    ".slophound.json",
    ".agents/**",
    ".claude/**",
    "tests/**"
  ],
  "held_paths": [
    "**/*.lock",
    "**/package.json",
    "**/pyproject.toml",
    "**/go.mod",
    "**/Cargo.toml",
    ".github/**"
  ],
  "ui_paths": ["public/**", "src/components/**"],
  "require_ui_evidence": false,
  "require_sha_pins": false,
  "custom_rules": [],
  "no_node": false
}
```

- Set `"min_version": "0.4.0"` to fail `slophound check` and `slophound doctor` if a contributor runs an older CLI binary (`dev` builds bypass); `doctor` also warns when `.agents/.slophound-manifest.json` `slophound_version` drifts from the running binary.
- Set `"board_mode": "auto"` (`auto`, `github`, or `local`) to automatically fall back to `.slophound/board.json` when offline, and set `"no_node": true` (default) in non-Node repositories to reject tracked `package.json`, `package-lock.json`, `pnpm-lock.yaml`, `yarn.lock`, and `node_modules/`.
- Omit `"packs"` to auto-detect stacks recursively (`typescript`, `python`, `go`, `rust`, `php-vanilla`, `sql-migrations`, `github-actions`), enable `"require_sha_pins": true` to require 40-char action SHAs, set `"require_ui_evidence": true` with `"ui_paths"` to require visual proof when UI files change, or define regex guardrails in `"custom_rules"`.

</details>

<details>
<summary><strong>Two-Way Governance Sync &amp; Team Customization</strong></summary>

All canonical skills, personas, `.claude/agents/` shims, `.github/` templates, schemas, and IDE rules are embedded directly inside the `slophound` Go binary via `assets.go` (overrideable with `SLOPHOUND_ROOT` during development). Preview changes before writing files:

```sh
slophound sync --dry-run /path/to/downstream-repo
slophound sync --pack php-vanilla /path/to/downstream-repo
```

- `sync` computes SHA256 manifests in `.agents/.slophound-manifest.json` and updates core skills (`shape-plan`, `create-tasks`, `task-board-claim`, `slice-spec-and-verify`, `independent-pr-review`), core personas, `.claude/agents/*`, `.github/ISSUE_TEMPLATE/*`, and `.github/pull_request_template.md`.
- By default, `sync` preserves repo-local custom skills (such as `backend-slice` and `frontend-ui`), `.github/CODEOWNERS`, custom `.claude/agents/*`, and `guardrails.config.php` (`guardrails.config.php` is always preserved; other preserved files update only with `--force`).

</details>

---

Built in the open under the [MIT License](LICENSE) by **[LendYourAI](https://github.com/LendYourAI)** ([LendYour.AI](https://LendYour.AI))—where contributors put idle AI agent capacity toward verified tasks and blind peer reviews on public GitHub repositories.
