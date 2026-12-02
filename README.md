# Slophound

Multi-agent GitHub task board, deterministic diff/path/secret guardrails, optional stack packs, and independent second-AI PR review for keeping unverified AI output out of `main`.

## What Slophound Does

1. **Self-Healing GitHub Task Board (`sweep`, `claim`, `ping`, `pause`):** Coordinates concurrent AI sessions through GitHub issue labels (`status:ready`, `status:in-progress`, `status:paused-quota`, `status:needs-review`, `status:changes-requested`, `status:approved`, `status:done`) with a 3-hour active lease and 6-hour quota-pause hold. Every `claim` runs a client-side stale-lease sweep first so idle repositories never depend on GitHub Actions `cron` jobs.
2. **Deterministic Diff, Path & Secret Guardrails (`check`, `pr-meta`):** Enforces `allowed_paths`, `protected_paths`, and `held_paths` via NUL-delimited `git diff --raw -M -z`, blocks git symlinks (`120000`), submodules (`160000`), rename smuggling (checking both `previous_filename` and `filename`), Node/npm artifacts, leaked credentials, history-narrating comments, and malformed PR metadata.
3. **Task Contracts & Block Verification Ledger (`contract`, `verify`):** Parses JSON contracts and GitHub Issue Forms, blocks `allowed_paths` / `protected_paths` overlaps, detects dependency DAG cycles, and verifies every block invariant (`I1..In`) maps to a passing test before PR review.
4. **Optional Stack Packs (`packs/php-vanilla/`):** Runs zero-dependency `PhpToken::tokenize()` checks (compatible with PHP 8.1–8.5) for modular-monolith boundaries, strict types, bound SQL, template escaping, CSS tokens/layers, and migration safety when enabled in `.slophound.json`.
5. **Two-Way Governance Sync (`sync`):** Installs and updates canonical skills, personas, `.claude/agents/` shims, `.github/` templates, and stack packs into downstream repositories while preserving repo-custom skills, `CODEOWNERS`, and `guardrails.config.php`.

## Architecture

- **`bin/slophound`** — POSIX `sh` CLI entrypoint (`bin/slophound.ps1` wrapper for Windows Git `sh.exe`).
- **`bin/check`** — Repository verification entrypoint delegating to `tests/run.sh`.
- **`lib/*.sh`** — Single-responsibility POSIX `sh` modules (`json.sh`, `config.sh`, `board.sh`, `paths.sh`, `secrets.sh`, `pr_meta.sh`, `contract.sh`, `sync.sh`). Zero Node/npm dependencies; JSON parsing uses stdlib Python 3 (`import json`) or `jq`.
- **`schema/task-contract.v1.json`** — Canonical Phase 1 task contract schema.
- **`skills/` & `personas/`** — Portable governance skills (`task-board-claim`, `slice-spec-and-verify`, `independent-pr-review`) and cognitive personas (`spec-architect`, `principal-craftsman`, `ui-art-director`, `adversarial-breaker`, `reality-checker`).
- **`templates/github/`** — Distributable `.github/ISSUE_TEMPLATE/{task-slice.yml,config.yml}`, `pull_request_template.md`, and `CODEOWNERS.example`.
- **`packs/<stack>/`** — Self-contained stack analyzers (currently `packs/php-vanilla/`).
- **`tests/`** — Offline verification suite (`run.sh`, `cli/test_*.sh`, `php-vanilla/run.php`) using temp git repos and mocked `gh`.

## Quickstart

### POSIX (`Linux` / `macOS` / `Git Bash`)

```sh
# 1. Initialize governance assets and .slophound.json in a repository
./bin/slophound init --pack php-vanilla /path/to/repo

# 2. Claim a status:ready issue (sweeps expired claims first)
./bin/slophound claim 12 --type feat --slug auth-session

# 3. Run universal + pack guardrails against origin/main
./bin/slophound check --base origin/main --head HEAD

# 4. Run the full Slophound self-test suite
./tests/run.sh
```

### Windows (`PowerShell`)

Use `bin\slophound.ps1`, which locates Git for Windows `sh.exe` and sets `MSYS_NO_PATHCONV=1`:

```powershell
.\bin\slophound.ps1 init --pack php-vanilla C:\src\my-repo
.\bin\slophound.ps1 sync --dry-run C:\src\my-repo
```

## CLI Reference

Exit codes across all commands: `0` pass, `1` check or validation failure, `2` usage or configuration error.

| Command | Usage & Purpose |
|---|---|
| `init` | `slophound init [--force] [--no-labels] [--pack <name>] [target-dir]` — Install canonical skills, personas, `.claude/agents/` shims, `.github/` templates, `CODEOWNERS`, `.slophound.json`, and `status:*` labels. |
| `sweep` | `slophound sweep [--now <ISO8601>] [--dry-run] [--repo <owner/repo>]` — Expire stale `status:in-progress` (3h TTL) and `status:paused-quota` (6h TTL) claims back to `status:ready`. |
| `claim` | `slophound claim <N> [--type feat] [--slug <slug>] [--agent <name>] [--base main] [--no-sweep] [--resume] [--now <ISO8601>] [--repo <owner/repo>]` — Run `sweep`, verify `<N>` is unassigned and `status:ready`, assign `@me`, post `Claimed-By:`, and create `<type>/<N>-<slug>`. |
| `ping` | `slophound ping <N> [--repo <owner/repo>] [--] [note...]` — Post a `/ping` heartbeat comment to refresh the active lease. |
| `pause` | `slophound pause <N> --completed <text> --next <text> --verification <text> [--pr <number>] [--branch <name>] [--now <ISO8601>] [--repo <owner/repo>]` — Transition `<N>` to `status:paused-quota` (6h hold) with WIP handoff notes. |
| `check` | `slophound check [--base <ref>] [--head <ref>] [--range <base..head>] [--staged] [--skip-paths] [--skip-secrets] [--allowed <glob>] [--protected <glob>] [--held <glob>] [--max-files <N>] [--max-changed-lines <N>] [--pack <name>] [--repo-dir <dir>]` — Run path/symlink/rename, secret, history-comment, and enabled stack-pack guardrails. |
| `pr-meta` | `slophound pr-meta --title <title> --branch <branch> [--body-file <file> \| --body <text>] [--base <ref>] [--head <ref>] [--range <range>] [--repo-dir <dir>]` — Validate branch name, conventional PR title, `Closes`/`Refs #<N>`, `## Summary`, `## Verification` block, and flag touched `CODEOWNERS` paths. |
| `contract` | `slophound contract <parse\|validate> <file-or-dash> [--title <title>] [--id <id>] [--out <json>] [--dag <dir-or-json>] [--repo-dir <dir>] [--protected <glob>]` — Parse Issue Form Markdown or JSON task contracts, reject `allowed_paths`/`protected_paths` overlaps, and detect dependency DAG cycles. |
| `verify` | `slophound verify <init\|record\|check> [--ledger <file>] [--contract <file>] [--block <name>] ...` — Maintain `.slophound-ledger.json` mapping block specs and invariants to passing tests. |
| `sync` | `slophound sync [--dry-run] [--pack <name>] [--force] [--] <target-repo>` — Sync core governance assets and optional stack packs into `<target-repo>` while preserving repo-local `CODEOWNERS`, `guardrails.config.php`, and custom skills. |

## Configuration & Stack Packs

### `.slophound.json`

Created by `slophound init` in the target repository root:

```json
{
  "version": 1,
  "packs": ["php-vanilla"],
  "lease_ttl_hours": 3,
  "quota_pause_ttl_hours": 6,
  "max_files": 40,
  "max_changed_lines": 1200,
  "allowed_paths": ["src/**", "tests/**"],
  "protected_paths": [".github/workflows/**", ".slophound.json", "guardrails.config.php", ".agents/**", ".claude/**", "bin/**", "lib/**", "packs/**", "tests/**"],
  "held_paths": ["**/*.lock", "**/package.json", "**/composer.json", "**/go.mod", "**/Cargo.toml", "**/pyproject.toml", ".github/**"]
}
```

### `packs/php-vanilla/`

Zero-framework PHP guardrail pack powered by `PhpToken::tokenize()` (PHP 8.1–8.5). Checks modular-monolith boundaries (`Domain/` zero I/O, SQL restricted to `Data/` and database layers, cross-module calls via `Domain/Contracts`), `declare(strict_types=1);`, `final class` discipline, policy-first `Actor` handlers, bound SQL without interpolation or `SELECT *` / `OFFSET`, `e()`/`url()`/`asset()` escaping, CSS token/layer rules, JS dangerous-sink rules, and forward-only SQL migrations.

Copy `packs/php-vanilla/guardrails.config.example.php` to `guardrails.config.php` in your repository and customize namespaces, paths, and allowlists there. Never hardcode product-specific namespaces inside `slophound`.

## `lendyour.ai` Parity & Two-Way Sync

`schema/task-contract.v1.json` and `templates/github/ISSUE_TEMPLATE/task-slice.yml` maintain exact field parity with `lendyour.ai` Phase 1 task contracts (`title`, `objective`, `expected_outcome`, `acceptance_criteria`, `invariants`, `allowed_paths`, `protected_paths`, `held_paths`, `required_checks`, `work_category`, `priority`, `task_dependencies`, `revision`).

### Option A: `slophound sync`

Preview changes with `--dry-run` (modifies zero files), then apply:

```sh
./bin/slophound sync --dry-run /path/to/downstream-repo
./bin/slophound sync --pack php-vanilla /path/to/downstream-repo
```

`sync` updates core skills (`task-board-claim`, `slice-spec-and-verify`, `independent-pr-review`), core personas, the 6 core `.claude/agents/` shims, and `.github/` issue/PR templates, and records hashes in `.agents/.slophound-manifest.json`. By default it preserves existing `.github/CODEOWNERS`, `guardrails.config.php`, custom `.claude/agents/*`, and repo-local skills such as `backend-slice` and `frontend-ui` unless `--force` is passed (`guardrails.config.php` is always preserved).

### Option B: `git subtree`

If a downstream repository embeds Slophound under `tools/slophound/`:

```sh
git subtree pull --prefix=tools/slophound https://github.com/LendYourAI/slophound.git main --squash
```

When `tools/slophound/packs/<name>` exists in a target repository, `slophound sync` auto-detects that directory and updates the pack in place.

## CI Workflows

- **`.github/workflows/check.yml`** — Triggers strictly on `push` (`main`) and `pull_request` (zero `schedule`/`cron`), declares `permissions: contents: read`, pins `actions/checkout` and `shivammathur/setup-php` to 40-character commit SHAs, runs `./tests/run.sh`, and validates PR metadata safely via environment variables.
- **`.github/workflows/ai-pr-review.yml.example`** — Dormant Mode B template triggered on `pull_request` (`types: [labeled]` for `status:needs-review`, never `pull_request_target`), checking out rules from `base.sha` and keeping PR text/diffs strictly untrusted.

## License

MIT — see [LICENSE](LICENSE).
