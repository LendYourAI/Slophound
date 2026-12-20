<div align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/slophound-logo.svg">
    <source media="(prefers-color-scheme: light)" srcset="docs/assets/slophound-logo-light.svg">
    <img alt="Slophound" src="docs/assets/slophound-logo.svg" width="128">
  </picture>

  <h1>Slophound</h1>

  <p><strong>Keep AI slop out of <code>main</code>.</strong></p>

  <p>Fast local code guardrails, race-free GitHub task claiming for 1 to 500+ agents, and blind peer PR review in one zero-dependency binary.</p>

  <p>
    <a href="#try-it-in-30-seconds">Install</a> &middot;
    <a href="#why-slophound">What It Does</a> &middot;
    <a href="#how-it-works">How It Works</a> &middot;
    <a href="#reference">Reference</a>
  </p>
</div>

---

## Try It in 30 Seconds

```sh
curl -fsSL https://raw.githubusercontent.com/LendYourAI/slophound/main/install.sh | sh   # macOS/Linux
irm https://raw.githubusercontent.com/LendYourAI/slophound/main/install.ps1 | iex      # Windows
go install github.com/LendYourAI/slophound/cmd/slophound@latest                        # Go 1.21+
```

```sh
slophound audit              # 0-100 health score across tracked files
slophound init               # Add .slophound.json, agent skills & IDE adapters
slophound hook install --all # Guard every git commit and editor edit turn
slophound ui                 # Open the local read-only dashboard (127.0.0.1)
```

Keep tools current with `slophound update`, or cleanly remove everything with `slophound deinit` and `slophound uninstall`.

## Why Slophound

| Without Slophound | With Slophound |
|---|---|
| Type suppressions, skipped tests, and weakened configs sneak past review | Blocked locally in milliseconds before broken edits leave your worktree |
| Duplicate logic blocks, oversized functions, and drifted lockfiles bloat PRs | Caught automatically across diffs, manifests, and language AST analyzers |
| Hardcoded secrets, SQL string formatting, and unsafe CI workflows slip in | Stopped at commit and PR time with built-in security and stack packs |
| Parallel coding agents overwrite the same issue, branch, or files | Race-free task claiming, isolated git worktrees, and path fences keep teams clear |
| Self-approved agent PRs rubber-stamp defects or loop on minor style nits | Blind second-agent review and a bounded 3-round gate protect `main` |

```text
$ slophound check --dirty
[SLOP-SILENCE]        src/auth/session.ts:18 — @ts-ignore added without justification
[SLOP-CONFIG-WEAKEN]  tsconfig.json:4 — weakening TypeScript compiler check ("strict": false)
[SLOP-MEGA-FUNC]      internal/billing/sync.go:12 — function processBatch spans 142 lines (limit 120)
[DEP-LOCKFILE-DRIFT]  package.json — manifest changed without updating package-lock.json
[GO-SQL-SPRINTF]      internal/store/user.go:22 — dynamic SQL built with fmt.Sprintf; use bound parameters
slophound check: FAIL | files=4 (+38/-4) | stacks=go,typescript | findings=5 | 14ms
```

### Model & Harness Agnostic (Zero Commands Required)

Speak to any coding agent or IDE in plain English. `slophound init` installs shared `AGENTS.md` instructions, skills, and MCP tools while live `--dirty` hooks check every edit turn automatically.

### Scale From 1 Dev to 500 Concurrent Agents (`slophound claim --next`)

Solo developers run instant checks or offline local boards, while large swarms coordinate through `slophound claim --next` and isolated `--worktree` checkouts. Optimistic compare-and-swap locks prevent duplicate claims and client-side sweeps reclaim expired leases without cron jobs.

### Instant Legacy Adoption & Code Scanning (`audit`, `baseline` & SARIF)

Score any existing repository in seconds with `slophound audit` and freeze legacy findings via SHA256 fingerprints using `slophound baseline create` without storing raw secrets. Export SARIF 2.1.0 to GitHub Code Scanning so teams fail only on newly introduced defects.

### Built-In Visual Dashboard (`slophound ui`)

Launch `slophound ui` to inspect repository health scores, baseline status, active task leases, git worktrees, and rule explanations in a read-only browser view. The server binds strictly to `127.0.0.1` with zero external network requests.

## How It Works

```mermaid
flowchart LR
    A["Plan or Prompt"] --> B["Race-Free Task Claim (--next / --worktree)"]
    B --> C["<50ms Slop, AST & Dep Check"]
    C --> D["Blind 2nd-Agent Review (3-Round Gate)"]
    D --> E["Clean main"]
```

Every change flows from plain-English triage or a claimed board task through millisecond local checks into an isolated second-session PR review gate before merging to `main`.

## Reference

<details>
<summary><strong>GitHub Action &amp; SARIF 2.1.0 Code Scanning</strong></summary>

Add `.github/workflows/slophound.yml` to enforce path fences, secret scanning, anti-slop rules, and SARIF 2.1.0 Code Scanning uploads on every pull request:

```yaml
on: [pull_request]
jobs:
  slophound:
    runs-on: ubuntu-latest
    permissions:
      contents: read
      security-events: write
    steps:
      - uses: actions/checkout@v4
        with: { fetch-depth: 0 }
      - uses: LendYourAI/slophound@v0
        with:
          upload-sarif: 'true'
          sarif-file: 'slophound.sarif'
```

- Generate SARIF locally with `slophound check --format sarif --sarif-out slophound.sarif` or `slophound audit --format sarif --sarif-out slophound.sarif`.
- GitHub Releases publish SHA256-verified archives for macOS, Linux, and Windows (`amd64` and `windows/arm64`), alongside Homebrew (`slophound.rb`) and Scoop (`slophound.json`) manifests.

</details>

<details>
<summary><strong>Supported IDEs, Agent Harnesses &amp; Models</strong></summary>

All adapters share the universal `AGENTS.md` contract, `.agents/skills/` playbooks (`shape-plan`, `create-tasks`, `task-board-claim`, `slice-spec-and-verify`, `independent-pr-review`, `test-audit`), `.agents/personas/`, and `slophound mcp` stdio JSON-RPC 2.0 tools (`slophound_check`, `slophound_status`, `slophound_doctor`, `slophound_context`, `slophound_review_pack`, `slophound_review_gate`, `slophound_plan_check`, `slophound_plan_preview`, `slophound_explain`, `slophound_audit`).

| Agent / IDE / Runtime | Auto-Generated Adapters &amp; Hooks | Supported Models &amp; Transports |
|---|---|---|
| **Claude Code** | `CLAUDE.md`, `.claude/agents/*`, `.claude/settings.json` (`--dirty` hooks), `.mcp.json` | Claude models via CLI, desktop, or MCP stdio |
| **Cursor** | `.cursor/rules/slophound.mdc`, `.cursor/mcp.json` | Any Cursor-hosted or BYO model + MCP stdio |
| **Windsurf** | `.windsurf/rules/slophound.md`, `AGENTS.md`, `.agents/skills/` | Any Windsurf Cascade model + MCP stdio |
| **GitHub Copilot / VS Code** | `.github/copilot-instructions.md`, `.vscode/mcp.json`, `AGENTS.md` | VS Code / JetBrains Copilot models + MCP stdio |
| **Google Antigravity** | `AGENTS.md`, `.agents/skills/`, `.agents/personas/`, MCP stdio | Multi-model agent sessions via MCP stdio |
| **Gemini CLI** | `GEMINI.md`, `mcpServers.slophound` in `.gemini/settings.json` | Gemini models via terminal CLI |
| **OpenAI Codex** | `AGENTS.md`, `.agents/skills/`, `.agents/personas/` | Codex CLI, cloud, or IDE sandboxes |
| **Cline / Roo / Kilo** | `.clinerules/slophound.md`, `.roo/rules/slophound.md`, `.kilocode/rules/slophound.md` | Hosted APIs or local open-weight endpoints |
| **Continue.dev (Ollama / LM Studio / vLLM)** | `.continue/rules/slophound.md`, `AGENTS.md`, MCP stdio | Self-hosted open-weight models + APIs |
| **JetBrains Junie** | `.junie/guidelines.md`, `AGENTS.md`, `.agents/skills/` | IntelliJ, GoLand, PyCharm, WebStorm, PhpStorm |
| **Aider** | `.aider.conf.yml` (`read: [AGENTS.md]`) | Any LiteLLM, cloud API, or local model |
| **OpenCode &amp; Zed** | `AGENTS.md`, `.agents/skills/`, `slophound mcp` stdio config | Any configured provider + MCP stdio |

</details>

<details>
<summary><strong>Built-In Language, Surface &amp; Supply-Chain Packs</strong></summary>

Every analyzer is compiled into the standalone Go binary with zero external runtimes required. Inspect rules anytime via `slophound rules` and `slophound explain <RULE-ID>`.

| Pack | Auto-Detection Triggers | Deterministic Checks |
|---|---|---|
| **Universal** (`always on`) | Runs on every diff and audit | `SLOP-CONFLICT`, `SLOP-STUB`, `SLOP-SILENCE`, `SLOP-TEST-SKIP`, `SLOP-TEST-EMPTY`, `SLOP-SWALLOW`, `SLOP-DEBUG`, `SLOP-NARRATION`, `SLOP-CONFIG-WEAKEN`, `SLOP-DUP-BLOCK`, `SLOP-MEGA-FUNC`, `DEP-LOCKFILE-DRIFT`, `DEP-UNTRUSTED-SOURCE`, path/symlink/rename gates, secret scanning, `no_node`, `custom_rules` |
| **TypeScript / JS** (`typescript`) | `tsconfig.json` or `package.json` | `TS-UNPINNED-DEP`, `TS-PUBLIC-SECRET`, `TS-ANY`, `TS-EVAL`, `TS-DANGEROUS-HTML` |
| **Python** (`python`) | `pyproject.toml`, `setup.py`, or `requirements.txt` | `PY-SHELL-INJECT`, `PY-UNSAFE-EVAL`, `PY-MUTABLE-DEFAULT`, `PY-WILDCARD-IMPORT`, `PY-FSTRING-SQL` |
| **Go AST** (`go`) | `go.mod` | `go/parser` + `go/ast` checks: `GO-SQL-SPRINTF`, `GO-PROD-PANIC`, `GO-TODO-CONTEXT`, `GO-DEFAULT-HTTP` |
| **Rust** (`rust`) | `Cargo.toml` | `RS-UNWRAP`, `RS-PLACEHOLDER`, `RS-UNSAFE-SAFETY` (`unsafe` missing `// SAFETY:`) |
| **PHP Modular** (`php-vanilla`) | `composer.json` + (`guardrails.config.php`, `src/Modules/`, or `src/Kernel/`) | 21 Go-native lexer rules: `Domain/` zero I/O, SQL restricted to `Data/`, strict types, bound SQL, escaping, CSS tokens, immutable migrations |
| **SQL Migrations** (`sql-migrations`) | `.sql` under `migrations/`, `db/migrations/`, `sql/migrations/`, `prisma/migrations/` | `SQL-MIGRATION-IMMUTABLE`, `SQL-DESTRUCTIVE-DDL`, `SQL-SELECT-STAR`, `SQL-OFFSET-PAGINATION` |
| **GitHub Actions** (`github-actions`) | `.github/workflows/*.yml\|yaml` | `GHA-SCRIPT-INJECT`, `GHA-PR-TARGET`, optional `GHA-UNPINNED-ACTION` (`require_sha_pins`) |

</details>

<details>
<summary><strong>Multi-Agent Task Board Lifecycle &amp; .slophound.json Reference</strong></summary>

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

- Every `slophound claim` sweeps expired `status:in-progress` (`3h`) and `status:paused-quota` (`6h`) leases client-side with zero cron jobs, and promotes closed-dependency `status:blocked` waves. Offline repositories can use `.slophound/board.json` (`--local`) and promote later via `slophound board export-github`.
- Active leases stay alive via heartbeat comments (`Claimed-By:`, `/ping`, `Status: status:paused-quota`) or newer branch commits. `slophound review submit` validates findings, syncs labels, and enforces `slophound review-gate` (up to 3 rounds before `status:blocked-human`; solo repos can run an isolated zero-context reviewer with `--allow-same-user` or `review-pack --claim`).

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
  "max_function_lines": 120,
  "allowed_paths": ["src/**", "tests/**"],
  "protected_paths": [".github/workflows/**", ".slophound.json", ".agents/**", ".claude/**", "tests/**"],
  "held_paths": ["**/*.lock", "**/package.json", "**/pyproject.toml", "**/go.mod", "**/Cargo.toml", ".github/**"],
  "ui_paths": ["public/**", "src/components/**"],
  "require_ui_evidence": false,
  "require_sha_pins": false,
  "custom_rules": [
    {
      "id": "CUSTOM-NO-URGENT-TODO",
      "severity": "error",
      "pattern": "TODO\\(urgent\\)",
      "paths": ["src/**"],
      "message": "Resolve urgent TODO before merging"
    }
  ],
  "no_node": false
}
```

- `"min_version"` fails `slophound check` and `slophound doctor` on older binaries (`dev` builds bypass); `"max_function_lines"` tunes `SLOP-MEGA-FUNC` (`0` disables); `"board_mode"` (`auto`, `github`, or `local`) controls task-board routing.
- `"custom_rules"` adds repo-local regex guardrails on added diff lines, while `slophound sync` and `slophound update` track SHA256 hashes in `.agents/.slophound-manifest.json` without overwriting repo-custom skills, `.github/CODEOWNERS`, or `guardrails.config.php`.

</details>

<details>
<summary><strong>Full CLI Reference</strong></summary>

Exit codes across all commands: `0` pass, `1` guardrail or validation failure, `2` usage, configuration, or runtime error.

| Command | Usage &amp; Key Flags | Purpose |
|---|---|---|
| `init` | `slophound init [--agents auto\|all\|...] [--force] [--no-labels] [--pack <name>] [target-dir]` | Install canonical `.agents/` skills &amp; personas, IDE adapters, `.github/` templates, `.slophound.json`, and `status:*` labels. |
| `audit` | `slophound audit [--repo-dir <dir>] [--pack <name>] [--baseline <file>\|--no-baseline] [--format text\|json\|github\|sarif] [--sarif-out <path>]` | Scan all tracked non-binary files and output a deterministic 0-100 health score. |
| `baseline` | `slophound baseline <create\|check\|status> [--file <path>] [--pack <name>] [--format text\|json]` | Freeze legacy findings via SHA256 fingerprints in `.slophound-baseline.json` without storing raw secrets. |
| `ui` | `slophound ui [--port <N>] [--no-open] [--repo-dir <dir>]` | Start the read-only local web dashboard bound strictly to `127.0.0.1`. |
| `rules` / `explain` | `slophound rules [--pack <name>] [--category <cat>] [--format text\|json]` / `slophound explain <RULE-ID>` | List built-in guardrail rules and print rationale plus bad-vs-good examples. |
| `check` | `slophound check [--dirty] [--staged] [--base <ref>] [--head <ref>] [--range <a..b>] [--pack <name>] [--format text\|json\|github\|sarif] [--sarif-out <path>]` | Run diff, path/symlink/rename, `no_node`, `min_version`, secret, anti-slop, supply-chain, `SLOP-CONFIG-WEAKEN`, `custom_rules`, and pack checks. |
| `claim` / `sweep` | `slophound claim (<N> \| --next) [--worktree [<dir>]] [--resume] [--local]` / `slophound sweep [--dry-run]` | Sweep expired leases, promote unblocked waves, acquire CAS claim locks, and check out `&lt;type&gt;/&lt;N&gt;-&lt;slug&gt;` or an isolated worktree. |
| `board` | `slophound board <done\|export-github\|cleanup-worktrees> [--dry-run] [--local]` | Complete local tasks, export `.slophound/board.json` to GitHub, or prune closed-issue git worktrees (`cleanup-worktrees`). |
| `quick` / `context` | `slophound quick "<title>" [--type feat\|fix\|...] [--allow <glob>] [--local]` / `slophound context [--repo-dir <dir>] [--format text\|json]` | Create and claim a quick task (`quick`) or print a `&lt;350`-token resume briefing (`context`). |
| `ping` / `pause` / `status` | `slophound ping <N> [note...]` / `slophound pause <N> --completed ... --next ... --verification ...` / `slophound status [--local]` | Extend active `3h` leases, pause for `6h` with handoff notes, or inspect active issues, TTLs, and PRs. |
| `plan` | `slophound plan <init\|check\|preview\|apply\|unblock> [<slices.json>] [--local] [--dry-run] [--out-map <file>]` | Scaffold `slices.json`, detect `PLAN-WAVE-COLLISION` and cycles, render Mermaid DAGs, publish issues, and promote waves. |
| `pr-meta` | `slophound pr-meta --title <title> --branch <branch> [--body-file <file>]` | Validate branch name, conventional title, issue link, `## Summary`, `## Verification`, `ui_paths` evidence, and `CODEOWNERS`. |
| `review` / `review-pack` / `review-gate` | `slophound review <pack\|submit\|gate> <pr-ref> [--allow-same-user] [--body-file <file>]` / `slophound review-pack <pr> [--claim] [--allow-same-user]` / `slophound review-gate <pr>` | Build fenced blind review dossiers (with optional `--claim` 1h CAS lock), submit reviews, and enforce the 3-round gate. |
| `mcp` | `slophound mcp [--repo-dir <dir>]` | Run the zero-dependency stdio JSON-RPC 2.0 MCP server for agent harnesses and IDEs. |
| `contract` / `verify` | `slophound contract <parse\|validate>` / `slophound verify <init\|record\|check>` | Validate task contracts/DAGs and track invariant-to-test verification ledgers. |
| `hook` / `sync` / `doctor` | `slophound hook <install\|uninstall\|status> [--all]` / `slophound sync [--dry-run] [--force] <dir>` / `slophound doctor` | Manage git/IDE hooks, sync embedded skills/adapters, or diagnose git, `gh`, config, hooks, and manifest drift. |
| `update` / `upgrade` | `slophound update [--check] [--pre\|--prerelease] [--no-sync] [--version <tag\|latest>]` / `slophound upgrade [--check] [--pre\|--prerelease] [--sync]` | SHA256-verified binary upgrade (including `--pre` prereleases) and repository sync (`update`). |
| `deinit` / `uninstall` / `version` | `slophound deinit [--dry-run] [--purge]` / `slophound uninstall [--yes\|-y] [--dry-run]` / `slophound version` | Remove Slophound files/hooks cleanly, uninstall the binary, or print CLI version (`-V`, `-h`). |

</details>

---

Built in the open under the [MIT License](LICENSE) by **[LendYourAI](https://github.com/LendYourAI)** ([LendYour.AI](https://LendYour.AI))—where contributors put idle AI agent capacity toward verified tasks and blind peer reviews on public GitHub repositories.
