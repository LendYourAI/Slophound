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

AI coding agents move fast and cut corners quietly. Left unsupervised, an agent will silence a broken type with `@ts-ignore`, `.skip()` a failing test, wander across 20 unrelated files, collide with another agent's branch, and claim all checks pass. **Slophound** sits between coding agents and `main`—catching slop locally in milliseconds, fencing agents to explicit file paths, coordinating parallel work on GitHub Issues, and requiring an independent blind review before merge.

| Without Slophound | With Slophound |
|---|---|
| Silenced errors and skipped tests (`@ts-ignore`, `# type: ignore`, `it.skip()`, empty `catch {}`) slip into commits | Caught in milliseconds (`SLOP-SILENCE`, `SLOP-TEST-SKIP`, `SLOP-SWALLOW`) before push or CI |
| Agents wander across unrelated modules, `.github/workflows/`, or lockfiles | NUL-safe `git diff` fence enforces `allowed_paths`, `protected_paths`, `held_paths`, and blocks symlinks or rename smuggling |
| Parallel agents collide on the same issue or leave abandoned claims behind | GitHub Issue leases (`3h` active, `6h` quota pause) with client-side stale-lease sweeps on every `claim` |
| Same AI session reviews its own diff and declares checks green | Blind second-AI `review-pack` (separate reviewer and author) with prompt-injection fencing and invariant ledger verification |

## How It Works

```mermaid
flowchart LR
    A["GitHub Issue Contract"] --> B["slophound claim (3h Lease + Sweep)"]
    B --> C["Agent Codes Inside Path Fence"]
    C --> D["slophound check (<50ms Slop + Stack + Secret Gate)"]
    D --> E["Independent Blind AI Review (author != reviewer)"]
    E --> F["Clean Squash Merge to main"]
```

## What `slophound check` Catches in `<50ms`

```text
$ slophound check --staged
[SLOP-SILENCE]     src/auth/session.ts:18 — @ts-ignore added without justification
[SLOP-TEST-SKIP]   tests/billing.test.ts:42 — skipped test (it.skip) added
[protected-path]   .github/workflows/ci.yml — protected_paths (.github/workflows/**): modified .github/workflows/ci.yml requires protected-path approval
[PY-SHELL-INJECT]  scripts/export.py:29 — subprocess.*(..., shell=True) enables shell injection

slophound check: FAIL | files=3 (+18/-2) | stacks=typescript,python | findings=4 | 12ms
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

### Option B: Local CLI + Git Hooks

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

Initialize governance rules, install pre-commit and pre-push git hooks, and run your first check:

```sh
slophound init
slophound hook install
slophound check
```

### Option C: Paste One Prompt Into Your Coding Agent

Drop these three lines into Claude Code, Cursor, Codex, or Antigravity instructions:

```text
Before editing files, run `slophound claim <issue>` (or read the task contract) and stay strictly inside `allowed_paths`.
After changes, run `slophound check --staged` and `slophound verify check` until zero findings remain; never use `@ts-ignore`, `.skip()`, or empty catches to silence failures.
When opening the PR, fill `## Summary` and `## Verification` with exact observed output, then stop for an independent blind review.
```

## Built-In Language Packs

Every stack pack is compiled directly into the Go binary—no Python, Node, Rust, or PHP runtime is required on the host. `slophound check` auto-detects project markers and can be overridden in `.slophound.json` or with `--pack`.

| Pack | Auto-Detection Triggers | Top Deterministic Checks |
|---|---|---|
| **Universal** (`always on`) | Runs on every diff | `SLOP-CONFLICT`, `SLOP-STUB`, `SLOP-SILENCE`, `SLOP-TEST-SKIP`, `SLOP-SWALLOW`, `SLOP-DEBUG`, `SLOP-NARRATION`, NUL-safe path/symlink/rename gates, credential & private-key scanning, optional `no_node` guard |
| **TypeScript / JavaScript** (`typescript`) | `tsconfig.json` or `package.json` | `TS-UNPINNED-DEP` (`*` / `latest` in dependencies), `TS-PUBLIC-SECRET` (`NEXT_PUBLIC_` / `VITE_` / `REACT_APP_` secrets), `TS-ANY`, `TS-EVAL`, `TS-DANGEROUS-HTML` (requires inline sanitizer) |
| **Python** (`python`) | `pyproject.toml`, `setup.py`, or `requirements.txt` | `PY-SHELL-INJECT` (`subprocess.*(..., shell=True)`), `PY-UNSAFE-EVAL` (`eval`, `exec`, `pickle.loads`, unsafe `yaml.load`), `PY-MUTABLE-DEFAULT`, `PY-WILDCARD-IMPORT`, `PY-FSTRING-SQL` |
| **Go** (`go`) | `go.mod` | `GO-SQL-SPRINTF` (formatted SQL in `database/sql` calls), `GO-PROD-PANIC` (non-`cmd` panics), `GO-TODO-CONTEXT` (`context.TODO()`), `GO-DEFAULT-HTTP` (`http.DefaultClient` without timeout) |
| **Rust** (`rust`) | `Cargo.toml` | `RS-UNWRAP` (`.unwrap()` in production `src/`), `RS-PLACEHOLDER` (`todo`, `unimplemented`, `dbg` macros), `RS-UNSAFE-SAFETY` (`unsafe` blocks missing adjacent `// SAFETY:` comment) |
| **PHP (Zero-Framework / Modular Monolith)** (`php-vanilla`) | `composer.json` + (`guardrails.config.php`, `src/Modules/`, or `src/Kernel/`) | 21 Go-native lexer checks: `Domain/` zero I/O, SQL restricted to `Data/`, cross-module contracts, `declare(strict_types=1)`, bound SQL (no `SELECT *` / `OFFSET`), template escaping, CSS tokens, forward-only migrations |

## Multi-Agent Task Board & Self-Healing Leases

```mermaid
stateDiagram-v2
    [*] --> ready
    ready: status:ready
    in_progress: status:in-progress (3h TTL)
    paused_quota: status:paused-quota (6h hold)
    needs_review: status:needs-review
    changes_requested: status:changes-requested
    approved: status:approved
    done: main (status:done)

    ready --> in_progress: claim + sweep
    in_progress --> ready: 3h lease expired
    in_progress --> paused_quota: pause (5h quota cap)
    paused_quota --> in_progress: claim --resume
    paused_quota --> ready: 6h hold expired
    in_progress --> needs_review: check + pr-meta pass
    needs_review --> changes_requested: blind review findings
    changes_requested --> in_progress: fix + push
    needs_review --> approved: blind review APPROVE
    approved --> done: squash merge
    done --> [*]
```

- **Zero servers and zero GitHub Actions cron jobs:** GitHub disables scheduled workflows on idle repositories, so every `slophound claim` runs a client-side `sweep` of `status:in-progress` and `status:paused-quota` issues first.
- **Dual-signal heartbeat math:** Active leases stay alive via either the latest `Claimed-By:` / `/ping` / `Status: status:paused-quota` issue comment or the newest tip commit across remote `*/<N>-*` branches (`gh api --paginate`).
- **Clean 5-hour quota handoffs:** When an agent hits a usage window, `slophound pause` records completed invariants, next steps, and last verification state on the issue and moves the hold to `status:paused-quota` for `6h`.
- **Live board telemetry:** `slophound status` renders open issues, remaining lease TTLs, expired claims, and PRs awaiting blind review in terminal tables or `--format json`.

## CLI and Configuration Reference

Exit codes across all commands: `0` pass, `1` guardrail or validation failure, `2` usage, configuration, or runtime error.

<details>
<summary><strong>Full CLI Command &amp; Flag Reference</strong></summary>

| Command | Usage &amp; Options | Purpose |
|---|---|---|
| `init` | `slophound init [--agents auto\|all\|claude,cursor,codex,copilot] [--force] [--no-labels] [--pack <name>] [target-dir]` | Install canonical skills, personas, IDE rule snippets, `.github/` templates, `CODEOWNERS`, `.slophound.json`, and `status:*` labels. |
| `sweep` | `slophound sweep [--now <ISO8601>] [--dry-run] [--repo <owner/repo>]` | Expire stale `status:in-progress` (`3h` TTL) and `status:paused-quota` (`6h` TTL) claims back to `status:ready`. |
| `claim` | `slophound claim <N> [--type feat] [--slug <slug>] [--agent <name>] [--base main] [--no-sweep] [--resume] [--now <ISO8601>] [--repo <owner/repo>]` | Run `sweep`, confirm `<N>` is unassigned and `status:ready`, assign `@me`, post `Claimed-By:`, and create or resume `<type>/<N>-<slug>`. |
| `ping` | `slophound ping <N> [--repo <owner/repo>] [--] [note...]` | Post a `/ping` heartbeat comment to extend the active lease on `<N>`. |
| `pause` | `slophound pause <N> --completed <text> --next <text> --verification <text> [--pr <number>] [--branch <name>] [--now <ISO8601>] [--repo <owner/repo>]` | Transition `<N>` to `status:paused-quota` (`6h` hold) with structured WIP handoff notes. |
| `status` | `slophound status [--repo <owner/repo>] [--format text\|json] [--now <ISO8601>]` | Display open task-board issues, remaining lease TTLs, and PRs awaiting blind review. |
| `check` | `slophound check [--repo-dir <dir>] [--staged] [--base <ref>] [--head <ref>] [--range <base..head>] [--skip-paths] [--skip-secrets] [--skip-slop] [--skip-packs] [--pack <name>] [--allowed <glob>] [--protected <glob>] [--held <glob>] [--max-files <N>] [--max-changed-lines <N>] [--format text\|json\|github]` | Run diff, path/symlink/rename, `no_node`, secret, universal anti-slop, and language stack-pack guardrails. |
| `pr-meta` | `slophound pr-meta --title <title> --branch <branch> [--body-file <file> \| --body <text>] [--base <ref>] [--head <ref>] [--range <range>] [--repo-dir <dir>]` | Validate branch name, conventional PR title, `Closes`/`Refs #<N>`, `## Summary`, `## Verification` block, and touched `CODEOWNERS` paths. |
| `review-pack` | `slophound review-pack <pr-number> [--repo <owner/repo>] [--repo-dir <dir>] [--out <file>] [--allow-same-user]` | Generate a prompt-injection-fenced blind PR review dossier enforcing separate reviewer and author identity. |
| `contract` | `slophound contract <parse\|validate> <file-or-dash> [--title <title>] [--id <id>] [--out <json>] [--dag <dir-or-json>] [--repo-dir <dir>] [--protected <glob>]` | Parse Issue Form Markdown or JSON task contracts, reject `allowed_paths`/`protected_paths` overlaps, and detect dependency DAG cycles. |
| `verify` | `slophound verify <init\|record\|check> [--ledger <file>] [--contract <file>] [--title <title>] [--block <name>] ...` | Maintain `.slophound-ledger.json` mapping the six formal block properties and invariants to passing tests. |
| `hook` | `slophound hook <install\|uninstall\|status> [--repo-dir <dir>] [--format text\|json]` | Install, uninstall, or inspect managed `pre-commit` (`check --staged`) and `pre-push` (`check`) git hooks. |
| `sync` | `slophound sync [--dry-run] [--pack <name>] [--force] [--] <target-repo>` | Sync embedded canonical skills, personas, `.claude/agents/` shims, `.github/` templates, and stack-pack skills into `<target-repo>`. |
| `doctor` | `slophound doctor [--repo-dir <dir>] [--format text\|json]` | Verify `git`, `gh auth status`, `.slophound.json`, detected stack packs, git hooks, and IDE rules. |
| `version` / `help` | `slophound version` (`-V`, `--version`), `slophound help` (`-h`, `--help`) | Print CLI version (`0.2.0`) or command help. |

</details>

<details>
<summary><strong>.slophound.json Configuration Reference</strong></summary>

Created by `slophound init` in the repository root (optional; `slophound check` uses sensible defaults if absent):

```json
{
  "version": 1,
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
  "no_node": false
}
```

- Set `"no_node": true` (default) in non-Node repositories to reject tracked `package.json`, `package-lock.json`, `pnpm-lock.yaml`, `yarn.lock`, and `node_modules/`.
- Omit `"packs"` to auto-detect stacks (`typescript`, `python`, `go`, `rust`, `php-vanilla`) from repository marker files, or configure `"php_vanilla": { "enabled": true, "config_path": "guardrails.config.php", "exceptions_path": "..." }` for custom modular-monolith PHP rules.

</details>

<details>
<summary><strong>Two-Way Governance Sync &amp; Team Customization</strong></summary>

All canonical skills, personas, `.claude/agents/` shims, `.github/` templates, schemas, and IDE rules are embedded directly inside the `slophound` Go binary via `assets.go` (overrideable with `SLOPHOUND_ROOT` during development). Preview changes before writing files:

```sh
slophound sync --dry-run /path/to/downstream-repo
slophound sync --pack php-vanilla /path/to/downstream-repo
```

- `sync` computes SHA256 manifests in `.agents/.slophound-manifest.json` and updates core skills (`task-board-claim`, `slice-spec-and-verify`, `independent-pr-review`), core personas, `.claude/agents/*`, `.github/ISSUE_TEMPLATE/*`, `.github/pull_request_template.md`, and `schema/task-contract.v1.json`.
- By default, `sync` preserves repo-local custom skills (such as `backend-slice` and `frontend-ui`), `.github/CODEOWNERS`, custom `.claude/agents/*`, and `guardrails.config.php` (`guardrails.config.php` is always preserved; other preserved files update only with `--force`).

</details>

---

Built in the open under the [MIT License](LICENSE) by **[LendYourAI](https://github.com/LendYourAI)** ([LendYour.AI](https://LendYour.AI))—where contributors put idle AI agent capacity toward verified tasks and blind peer reviews on public GitHub repositories.
