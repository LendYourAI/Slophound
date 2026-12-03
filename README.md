<div align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/slophound-logo.svg">
    <source media="(prefers-color-scheme: light)" srcset="docs/assets/slophound-logo-light.svg">
    <img alt="Slophound" src="docs/assets/slophound-logo.svg" width="128">
  </picture>

  <h1>Slophound</h1>

  <p><strong>Keep AI slop out of <code>main</code>.</strong></p>

  <p>Deterministic diff guardrails, adaptive 4-lane agent triage, self-healing task boards, and blind peer PR review in one zero-dependency binary.</p>

  <p>
    <a href="#why-slophound">Why Slophound</a> &middot;
    <a href="#install-update--uninstall-in-seconds">Install &amp; Update</a> &middot;
    <a href="#zero-commands-required--works-automatically-with-your-agent--ide">Agents &amp; IDEs</a> &middot;
    <a href="#how-work-flows">How Work Flows</a> &middot;
    <a href="#built-in-language--surface-packs">Packs</a> &middot;
    <a href="#cli-and-configuration-reference">Reference</a>
  </p>
</div>

---

## Why Slophound

AI coding agents ship quickly by taking quiet shortcuts: weakening compiler settings, adding `@ts-ignore` or `.skip()`, leaking secrets, or editing outside their task scope. **Slophound** catches those failures deterministically in milliseconds on dirty worktrees, staged diffs, and pull requests before broken code reaches `main`. It pairs those guardrails with proportional 4-lane workflow triage, conflict-free task boards, and bounded 3-round blind PR review in a single binary with zero runtime dependencies.

| Without Slophound | With Slophound |
|---|---|
| Agents silence type checks, linters, and tests (`@ts-ignore`, `.skip()`, `"strict": false`, empty `catch`) | Blocked locally in milliseconds (`SLOP-SILENCE`, `SLOP-TEST-SKIP`, `SLOP-CONFIG-WEAKEN`, `SLOP-SWALLOW`) |
| Subtle AST, SQL, secret, and workflow injection bugs slip through superficial regex checks | Verified with Go `go/parser` AST analysis (`GO-*`), call-window scanners (`PY-*`, `RS-*`), `sql-migrations`, and `github-actions` |
| Agents either skip checks or bury small 1-file fixes in heavy planning ceremony | Proportional 4-lane triage matches ceremony to scope, while live `--dirty` hooks check every edit turn |
| Parallel agents overwrite shared files or leave stale claims blocking the board | Disjoint `allowed_paths` wave planning (`PLAN-WAVE-COLLISION`), path fences, and self-healing `3h` / `6h` leases |
| Self-approved AI PRs rubber-stamp defects or loop endlessly over minor style nits | Separate-session blind review (author cannot self-approve), strict `[DEFECT]` vs. tracked `[NIT]` rules, and `slophound review-gate` |

```text
$ slophound check --dirty
[SLOP-SILENCE]        src/auth/session.ts:18 — @ts-ignore added without justification
[SLOP-CONFIG-WEAKEN]  tsconfig.json:4 — weakening TypeScript compiler check ("strict": false)
[protected-path]      .github/workflows/ci.yml — protected_paths (.github/workflows/**): path .github/workflows/ci.yml requires protected-path approval
[GHA-SCRIPT-INJECT]   .github/workflows/ci.yml:14 — untrusted GitHub context interpolated directly inside run:; bind via env: first
[GO-SQL-SPRINTF]      internal/store/user.go:22 — dynamic SQL constructed with fmt.Sprintf/concatenation; use bound parameters ($1)

slophound check: FAIL | files=4 (+29/-3) | stacks=github-actions,go,typescript | findings=5 | 14ms
```

## Install, Update & Uninstall in Seconds

### Install the CLI Binary

**Linux / macOS:**

```sh
curl -fsSL https://raw.githubusercontent.com/LendYourAI/slophound/main/install.sh | sh
```

**Windows (PowerShell):**

```powershell
irm https://raw.githubusercontent.com/LendYourAI/slophound/main/install.ps1 | iex
```

**Go 1.21+ Toolchain (or Homebrew / Scoop from GitHub Releases via `slophound.rb` / `slophound.json`):**

```sh
go install github.com/LendYourAI/slophound/cmd/slophound@latest
```

### Zero-Config GitHub Action (6 Lines of YAML)

Add `.github/workflows/slophound.yml` to enforce path fences, secret scanning, anti-slop rules, and auto-detected stack packs on every pull request:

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

### Initialize, Update & Cleanly Remove

Initialize repository skills, IDE adapters, `.slophound.json`, and live git/IDE hooks in two commands:

```sh
slophound init
slophound hook install --all
```

Update both the installed binary and repository skills, personas, and IDE rules in one command:

```sh
slophound update
```

Remove Slophound cleanly from a repository (preserving user-written rules) or uninstall the CLI binary:

```sh
slophound deinit
slophound uninstall
```

## Zero Commands Required — Works Automatically With Your Agent & IDE

Once `slophound init` and `slophound hook install` are in place, you never have to remember CLI flags or prompt incantations. Speak to your agent in plain English and Slophound handles routing and verification automatically:

- **Messy everyday prompts auto-triage across 4 lanes:** Saying `"add referrals"` triggers `shape-plan` first; `"fix broken button"` runs read-only diagnosis and tests before choosing a fast fix or full plan; `"rename header"` cuts a branch, applies the change inside `allowed_paths`, and checks it without ticket overhead; `"grab next issue"` claims `status:ready` work via `task-board-claim` and `slice-spec-and-verify`.
- **Live `--dirty` hooks run on every turn:** Managed `PostToolUse` / `Stop` hooks and git `pre-commit` / `pre-push` hooks run `slophound check --dirty` (and `--staged`) automatically before broken code leaves your editor.
- **MCP tools load on demand:** `slophound mcp` serves `slophound_check`, `slophound_context`, `slophound_status`, `slophound_doctor`, `slophound_review_pack`, `slophound_review_gate`, `slophound_plan_check`, and `slophound_plan_preview` over stdio JSON-RPC 2.0.

### Supported Agents, IDEs & Models

All adapters share the universal `AGENTS.md` instructions, `.agents/skills/` playbooks, and `slophound mcp` server.

| Agent / IDE / Runtime | Auto-Generated Adapters & Hooks | Model & Transport Support |
|---|---|---|
| **Claude Code** | `CLAUDE.md`, `.claude/agents/*`, `.claude/settings.json` (`PostToolUse`/`Stop` `--dirty`), `.mcp.json` | Claude models via CLI / desktop / MCP stdio |
| **Cursor** | `.cursor/rules/slophound.mdc`, `.cursor/mcp.json`, `.cursor/hooks.json` | Any Cursor-hosted or BYO frontier model |
| **Windsurf** | `.windsurf/rules/slophound.md`, `AGENTS.md`, `.agents/skills/` | Any Windsurf Cascade model + MCP |
| **GitHub Copilot** | `.github/copilot-instructions.md`, `.vscode/mcp.json`, `AGENTS.md` | VS Code / JetBrains Copilot models + MCP |
| **Google Antigravity** | `AGENTS.md`, `.agents/skills/`, `.agents/personas/`, MCP stdio | Gemini & multi-model agent sessions |
| **Gemini CLI** | `GEMINI.md`, `.gemini/settings.json` (`slophound check --dirty` + MCP) | Gemini models via terminal CLI |
| **OpenAI Codex** | `AGENTS.md`, `.agents/skills/`, `.agents/personas/` | Codex CLI / cloud / IDE sandboxes |
| **Cline / Roo / Kilo** | `.clinerules/slophound.md`, `.roo/rules/slophound.md`, `.kilocode/rules/slophound.md` | Anthropic, OpenAI, OpenRouter, local endpoints |
| **Continue.dev (Ollama / LM Studio / vLLM)** | `.continue/rules/slophound.md`, `AGENTS.md`, MCP stdio | Local & self-hosted open-weight models + APIs |
| **JetBrains Junie** | `.junie/guidelines.md`, `AGENTS.md`, `.agents/skills/` | IntelliJ, GoLand, PyCharm, WebStorm, PhpStorm |
| **Aider** | `.aider.conf.yml` (`read: [AGENTS.md]`) | Any LiteLLM / API / local model |
| **OpenCode & Zed** | `AGENTS.md`, `.agents/skills/`, `slophound mcp` stdio config | Any configured provider + MCP stdio |

## How Work Flows

```mermaid
flowchart LR
    Prompt["Everyday Prompt"] --> Triage{"4-Lane Auto Triage"}
    Triage -->|"1-2 files (empty board)"| Fast["Lane 3 (Branch or Quick Tweak)"]
    Triage -->|"Bug report"| Diag["Lane 2 (Read-Only Diagnosis)"]
    Triage -->|"Big or vague feature"| Plan["Lane 1 (shape-plan + create-tasks)"]
    Triage -->|"status:ready issues"| Board["Lane 4 (slophound claim + slice)"]
    Diag --> Fast
    Diag --> Plan
    Plan --> Board
    Fast --> Check["slophound check --dirty (<50ms)"]
    Board --> Check
    Check --> Review["3-Round Blind Review (author != reviewer)"]
    Review --> Main["slophound review-gate + main"]
```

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

- **Zero servers and zero cron jobs:** Every `slophound claim` sweeps expired `status:in-progress` (`3h`) and `status:paused-quota` (`6h`) leases client-side and promotes closed-dependency `status:blocked` waves. Offline repositories can use `.slophound/board.json` (`--local`) and promote later with `slophound board export-github`.
- **Dual-signal heartbeat math:** Active leases stay alive via either the latest `Claimed-By:` / `/ping` / `Status: status:paused-quota` comment or the newest commit across matching remote `*/<N>-*` branches.
- **Bounded 3-round blind review:** `slophound review submit` validates findings, posts the review, syncs PR and issue labels, and enforces `slophound review-gate` (`Checked Head == headRefOid`, `APPROVE`, `0 [DEFECT]`, tracked `[NIT]` links, max 3 rounds before `status:blocked-human`). Solo repositories can run a separate zero-context reviewer subagent with `--allow-same-user`.

## Built-In Language & Surface Packs

Every pack is compiled into the standalone Go binary—no Node, Python, Rust, or PHP runtime is needed on the host. `slophound check` detects stacks recursively across roots and monorepo directories (`apps/*`, `packages/*`, `services/*`, `crates/*`, `backend`, `frontend`).

| Pack | Auto-Detection Triggers | Deterministic Checks |
|---|---|---|
| **Universal** (`always on`) | Runs on every diff | `SLOP-CONFLICT`, `SLOP-STUB`, `SLOP-SILENCE`, `SLOP-TEST-SKIP`, multi-line `SLOP-SWALLOW`, `SLOP-DEBUG`, `SLOP-NARRATION`, `SLOP-CONFIG-WEAKEN`, NUL-safe path/symlink/rename gates, credential & key scanning, `no_node`, `custom_rules` |
| **TypeScript / JS** (`typescript`) | `tsconfig.json` or `package.json` | `TS-UNPINNED-DEP`, `TS-PUBLIC-SECRET`, `TS-ANY`, `TS-EVAL`, `TS-DANGEROUS-HTML` |
| **Python** (`python`) | `pyproject.toml`, `setup.py`, or `requirements.txt` | `PY-SHELL-INJECT`, `PY-UNSAFE-EVAL`, `PY-MUTABLE-DEFAULT`, `PY-WILDCARD-IMPORT`, `PY-FSTRING-SQL` |
| **Go AST** (`go`) | `go.mod` | `go/parser` + `go/ast` checks: `GO-SQL-SPRINTF`, `GO-PROD-PANIC`, `GO-TODO-CONTEXT`, `GO-DEFAULT-HTTP` |
| **Rust** (`rust`) | `Cargo.toml` | `RS-UNWRAP`, `RS-PLACEHOLDER`, `RS-UNSAFE-SAFETY` (`unsafe` missing `// SAFETY:`) |
| **PHP Modular** (`php-vanilla`) | `composer.json` + (`guardrails.config.php`, `src/Modules/`, or `src/Kernel/`) | 21 Go-native lexer rules: `Domain/` zero I/O, SQL restricted to `Data/`, strict types, bound SQL, escaping, CSS tokens, immutable migrations |
| **SQL Migrations** (`sql-migrations`) | `.sql` under `migrations/`, `db/migrations/`, `sql/migrations/`, `prisma/migrations/` | `SQL-MIGRATION-IMMUTABLE`, `SQL-DESTRUCTIVE-DDL`, `SQL-SELECT-STAR`, `SQL-OFFSET-PAGINATION` |
| **GitHub Actions** (`github-actions`) | `.github/workflows/*.yml\|yaml` | `GHA-SCRIPT-INJECT`, `GHA-PR-TARGET`, optional `GHA-UNPINNED-ACTION` (`require_sha_pins`) |

## CLI and Configuration Reference

Exit codes across all commands: `0` pass, `1` guardrail or validation failure, `2` usage, configuration, or runtime error.

<details>
<summary><strong>Full CLI Reference</strong></summary>

| Command | Usage &amp; Key Flags | Purpose |
|---|---|---|
| `init` | `slophound init [--agents auto\|all\|...] [--force] [--no-labels] [--pack <name>] [target-dir]` | Install canonical `.agents/` skills &amp; personas, IDE adapters, `.github/` templates, `.slophound.json`, and `status:*` labels. |
| `update` | `slophound update [--check] [--no-sync] [--version <tag\|latest>] [--repo-dir <dir>]` | Upgrade the binary (SHA256-verified) and sync repository skills, personas, and IDE adapters in one command. |
| `deinit` | `slophound deinit [--dry-run] [--purge] [target-dir]` (alias: `remove`) | Cleanly remove Slophound files, hooks, and IDE rule entries while preserving user-written rules. |
| `uninstall` | `slophound uninstall [--dry-run] [--no-path]` (alias: `self-uninstall`) | Remove the installed `slophound` binary and clean PATH entries. |
| `quick` | `slophound quick <title> [--type feat\|fix\|...] [--slug <slug>] [--local]` | Create and claim a quick GitHub or local task, cut its branch, and bind `active-task.json`. |
| `context` | `slophound context [--repo-dir <dir>] [--format text\|json]` | Print a compact (`&lt;350`-token) resume briefing with branch, active fence, git state, and `Next:` action. |
| `plan` | `slophound plan <init\|check\|preview\|apply\|unblock> [<slices.json>] [--local] [--dry-run] [--out-map <file>]` | Scaffold `slices.json`, detect `PLAN-WAVE-COLLISION` and cycles, render Mermaid DAGs, publish issues, and promote waves. |
| `review` | `slophound review <pack\|submit\|gate> <pr-ref> [--allow-same-user] [--body-file <file>]` | Build fenced blind review dossiers (`pack`), post review + sync labels (`submit`), and enforce 3-round `gate`. |
| `mcp` | `slophound mcp [--repo-dir <dir>]` | Run the zero-dependency stdio JSON-RPC 2.0 MCP server (`slophound_check`, `slophound_context`, `slophound_status`, `slophound_doctor`, `slophound_review_pack`, `slophound_review_gate`, `slophound_plan_check`, `slophound_plan_preview`). |
| `check` | `slophound check [--dirty] [--staged] [--base <ref>] [--head <ref>] [--range <a..b>] [--pack <name>] [--format text\|json\|github]` | Run diff, path/symlink/rename, `no_node`, `min_version`, secret, anti-slop, `SLOP-CONFIG-WEAKEN`, `custom_rules`, and pack checks. |
| `claim` / `sweep` | `slophound claim <N> [--resume]` / `slophound sweep [--dry-run]` | Sweep expired leases, auto-promote closed-dependency waves, assign `@me`, and create or resume `&lt;type&gt;/&lt;N&gt;-&lt;slug&gt;`. |
| `ping` / `pause` | `slophound ping <N> [note...]` / `slophound pause <N> --completed ... --next ... --verification ...` | Extend active `3h` lease or transition to `status:paused-quota` (`6h` hold) with structured handoff notes. |
| `status` / `board` | `slophound status [--local] [--format text\|json]` / `slophound board <done\|export-github>` | Inspect open issues, lease TTLs, PRs in review, or manage offline `.slophound/board.json` items. |
| `pr-meta` | `slophound pr-meta --title <title> --branch <branch> [--body-file <file>]` | Validate branch name, conventional title, issue link, `## Summary`, `## Verification`, `ui_paths` evidence, and `CODEOWNERS`. |
| `review-pack` / `review-gate` | `slophound review-pack <pr> [--allow-same-user]` / `slophound review-gate <pr> [--max-rounds 3]` | Standalone dossier builder and merge-gate verifier (`Checked Head == headRefOid`, `0 [DEFECT]`, tracked `[NIT]`). |
| `contract` / `verify` | `slophound contract <parse\|validate>` / `slophound verify <init\|record\|check>` | Validate task contracts/DAGs and track invariant-to-test verification ledgers. |
| `hook` | `slophound hook <install\|uninstall\|status> [--git] [--claude] [--cursor] [--vscode\|--copilot] [--gemini] [--all]` | Install, inspect, or cleanly remove git hooks and IDE `--dirty` + MCP integrations. |
| `sync` / `doctor` | `slophound sync [--dry-run] [--pack <name>] [--force] <dir>` / `slophound doctor [--format text\|json]` | Sync embedded skills/adapters into a repo or diagnose git, `gh`, config, hooks, MCP, and manifest drift. |
| `upgrade` / `version` | `slophound upgrade [--check] [--sync] [--version <tag\|latest>]` / `slophound version` | Explicit binary self-upgrade (`self-update`) or print CLI version/help (`-V`, `-h`). |

</details>

<details>
<summary><strong>.slophound.json Reference</strong></summary>

Optional in the repository root (`slophound check` uses safe zero-config defaults when absent, and `slophound init` scaffolds a starter config):

```json
{
  "version": 1,
  "min_version": "1.0.0",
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

- `"min_version"` fails `slophound check` and `slophound doctor` if a contributor runs an older CLI binary (`dev` builds bypass); `doctor` also flags `.agents/.slophound-manifest.json` version drift.
- `"board_mode"` (`auto`, `github`, or `local`) falls back cleanly to `.slophound/board.json` offline; `"no_node": true` blocks Node/npm lockfiles and `node_modules/` in non-Node repos.
- Omit `"packs"` to auto-detect stacks recursively, enable `"require_sha_pins": true` to require 40-char GitHub Action SHAs, or set `"require_ui_evidence": true` with `"ui_paths"` to require visual proof on UI PRs.

</details>

<details>
<summary><strong>Customizing Rules &amp; Team Sync</strong></summary>

Add declarative regex guardrails directly in `.slophound.json` via `"custom_rules"` (matching file globs and added diff lines), and override stack skills under `.agents/skills/`:

```json
{
  "custom_rules": [
    {
      "id": "CUSTOM-NO-TODO-COMMENT",
      "severity": "error",
      "pattern": "TODO\\(urgent\\)",
      "paths": ["src/**"],
      "message": "Resolve urgent TODO before merging"
    }
  ]
}
```

- All canonical skills, personas, `.claude/agents/` shims, `.github/` templates, schemas, and IDE rules are compiled into `slophound` (overrideable via `SLOPHOUND_ROOT`).
- `slophound sync` (and `slophound update`) tracks SHA256 hashes in `.agents/.slophound-manifest.json`, updating core workflow files while preserving repo-local custom skills, `.github/CODEOWNERS`, custom `.claude/agents/*`, and `guardrails.config.php` (`--force` updates preserved skills/CODEOWNERS; `guardrails.config.php` is always kept).

```sh
slophound sync --dry-run /path/to/repo
slophound sync --pack php-vanilla /path/to/repo
```

</details>

---

Built in the open under the [MIT License](LICENSE) by **[LendYourAI](https://github.com/LendYourAI)** ([LendYour.AI](https://LendYour.AI))—where contributors put idle AI agent capacity toward verified tasks and blind peer reviews on public GitHub repositories.
