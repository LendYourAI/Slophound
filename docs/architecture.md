# Architecture

> Scope: directory responsibilities, Go 1.21+ stdlib-only core boundaries, embedded governance assets, compiled language packs, task-contract parity, and two-way sync. Related: [AGENTS.md](../AGENTS.md), [security.md](security.md), [testing.md](testing.md), [workflow.md](workflow.md).

## Directory Layout

| Path | Responsibility | Constraints |
|---|---|---|
| `go.mod` | Go module manifest (`github.com/LendYourAI/slophound`, `go 1.21`) | Zero third-party `require` dependencies (stdlib only) |
| `assets.go` | `go:embed` bundle for `.agents/skills/`, `.agents/personas/`, `templates/`, `schema/`, `internal/assets/ide/`, `packs/`, and `.claude/agents/` | Embedded into single binary; overrideable via `SLOPHOUND_ROOT` |
| `cmd/slophound/main.go` | Minimal binary entrypoint calling `internal/cli.NewApp` | Exit codes `0` pass, `1` check/validation failure, `2` usage/config/runtime error |
| `internal/cli/` | Command dispatcher (`init`, `sweep`, `claim`, `ping`, `pause`, `status`, `check`, `pr-meta`, `review-pack`, `contract`, `verify`, `sync`, `hook`, `doctor`, `version`, `help`) | Supports `--format text\|json\|github` on `check`, `status`, `hook`, and `doctor` |
| `internal/config/` | `.slophound.json` loader/validator and `DetectStacks` | Validates relative globs (rejects `..` and leading `/`); zero hardcoded repo names |
| `internal/gitdiff/` | NUL-delimited `git diff --raw -M -z` and `-U0` parser plus path/symlink/submodule/size/`no_node` enforcement | Checks both `previous_filename` and `filename` on renames; rejects `120000` and `160000` |
| `internal/secrets/` | Secret and sensitive-file scanner on added diff lines | Reports rule, path, and line only; never prints matched secret values |
| `internal/slop/` | Universal anti-slop scanner (`SLOP-CONFLICT`, `SLOP-STUB`, `SLOP-SILENCE`, `SLOP-TEST-SKIP`, `SLOP-SWALLOW`, `SLOP-DEBUG`, `SLOP-NARRATION`) and `slophound:ignore` parser | Runs on every diff; `SLOP-CONFLICT` cannot be suppressed |
| `internal/packs/` | Pack interface, registry (`all`), and Go-native packs (`typescript`, `python`, `golang`, `rust`, `phpvanilla`) | Zero external runtime dependencies; `phpvanilla` uses a custom Go PHP/CSS lexer |
| `internal/board/` | GitHub Task Board lifecycle (`sweep`, `claim`, `ping`, `pause`, `status`) | Zero-cron client-side sweeps; `gh api --paginate` branch tip + heartbeat comment math |
| `internal/prmeta/` | PR metadata validator (`pr-meta`) and blind review dossier builder (`review-pack`) | Enforces `reviewer != author` and fences untrusted PR text |
| `internal/contract/` & `internal/ledger/` | Issue Form / JSON contract parser, glob overlap & DAG cycle validator, and `.slophound-ledger.json` verifier | Exact field parity with `schema/task-contract.v1.json` |
| `internal/hooks/` | Managed `pre-commit` and `pre-push` git hook installer/status | Confines writes inside real `.git/hooks`; preserves user hooks |
| `internal/syncer/` & `internal/assets/` | Multi-IDE `init` (`claude`, `cursor`, `codex`, `copilot`), `sync`, and SHA256 manifest manager | Preserves repo-local custom skills, `CODEOWNERS`, and `guardrails.config.php` |
| `action.yml`, `install.sh`, `install.ps1` | Composite GitHub Action (`LendYourAI/slophound@v0`) and SHA256-verified installers | Verify checksums on HTTPS release downloads and fall back to Go source builds |
| `bin/slophound`, `bin/slophound.ps1`, `bin/check` | Thin repository launchers and check entrypoint | Delegate to `cmd/slophound` and `tests/run.sh` |
| `schema/`, `.agents/`, `packs/`, `templates/` | Canonical task-contract schema, portable agent skills & personas, symmetric stack-pack skills (`typescript`, `python`, `go`, `rust`, `php-vanilla`), and `.github/` templates | Embedded in binary cleanly with legacy `skills/`/`personas/` read aliases |
| `tests/run.sh` | Repository verification runner | Checks LF hygiene, `sh -n`, `no-node`, zero `.php`, zero hardcoded namespaces, `go vet`, `go test`, and binary smoke tests |

## Core Boundaries

1. **Zero-Dependency Go Binary:** `cmd/slophound` and `internal/*` compile with Go 1.21+ stdlib only and assume only `git` (and `gh` for task-board / `review-pack` GitHub commands). Node.js, npm, Python, and PHP runtimes are never required.
2. **Config-Driven Rules:** Repository limits (`allowed_paths`, `protected_paths`, `held_paths`, `max_files`, `max_changed_lines`, `no_node`, `packs`, `lease_ttl_hours`, `quota_pause_ttl_hours`) live in `.slophound.json`. Custom modular-monolith PHP settings live in `guardrails.config.php`.
3. **Stack-Pack Isolation:** Language packs implement `packs.Pack` (`Name`, `Detect`, `Check`) and register in `internal/packs/all`. Non-matching stacks are skipped automatically unless explicitly requested via `.slophound.json` or `--pack`.
4. **Two-Way Governance Sync Seam:** Embedded `.agents/{skills,personas}/`, `templates/github/`, `schema/`, `internal/assets/ide/`, and `packs/{typescript,python,go,rust,php-vanilla}/skills/` install cleanly into downstream repositories via `init` and `sync` without overwriting repo-local custom skills, `CODEOWNERS`, or `guardrails.config.php`.
