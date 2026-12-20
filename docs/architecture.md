# Architecture

> Scope: Go 1.21+ stdlib-only single-binary architecture of Slophound v0.6.1-alpha. Related: [AGENTS.md](../AGENTS.md), [security.md](security.md), [testing.md](testing.md), [workflow.md](workflow.md).

## Package Layout

- `cmd/slophound/main.go`: Thin entrypoint cleaning up any leftover `<exe>.old` self-update binary on startup and forwarding CLI args and standard streams to `internal/cli.NewApp`.
- `assets.go` & `internal/assets/`: Embeds `.agents/skills/`, `.agents/personas/`, `.github/pull_request_template.md`, `.github/ISSUE_TEMPLATE/`, `templates/github/CODEOWNERS.example`, `schema/`, `internal/assets/ide/`, `packs/`, and `.claude/agents/` cleanly into the Go binary (`//go:embed`).
- `action.yml`, `install.sh`, `install.ps1`, `.github/workflows/release.yml`: Verified HTTPS + SHA256 release wrappers across `linux`, `darwin`, and `windows` (`amd64` and `windows/arm64`) with local Go source fallback, `upload-sarif` support, plus Homebrew (`dist/slophound.rb`) and Scoop (`dist/slophound.json`) release manifest generation.
- `internal/cli/`: Command dispatcher (`init`, `sweep`, `claim`, `quick`, `ping`, `pause`, `status`, `board`, `check`, `audit`, `baseline`, `ui`, `rules`, `explain`, `context`, `pr-meta`, `review`, `review-pack`, `review-gate`, `mcp`, `contract`, `plan`, `verify`, `sync`, `deinit`, `hook`, `doctor`, `update`, `upgrade`/`self-update`, `uninstall`, `version`), output renderers (`text`, `json`, `github`, `sarif` 2.1.0 + `GITHUB_STEP_SUMMARY`), `ComputeNextHint` (`Next:` guidance), `doctor` readiness + `min_version`/manifest drift checks, `context` (<350-token resume briefing), and `mcp_bridge`.
- `internal/config/`: Parses and validates `.slophound.json` (`min_version` semver enforcement, `board_mode`, `max_function_lines`, `allowed_paths`, `protected_paths`, `held_paths`, `ui_paths`, `require_ui_evidence`, `require_sha_pins`, `custom_rules`, `php_vanilla`) and detects stacks recursively across root and monorepo subdirs (`apps/*`, `packages/*`, `services/*`, `crates/*`, `backend`, `frontend`, `sql-migrations`, `github-actions`).
- `internal/gitdiff/`: Runs `git diff --raw -M -C -z` and `--unified=0`, enforcing path/traversal/symlink/submodule/rename/size/`no_node` rules.
- `internal/secrets/`: Detects credential tokens, private keys, sensitive filenames, and high-entropy secret literals.
- `internal/rules/`: Central rule metadata catalog (`rules`, `explain`) covering universal, `slop`, `supply-chain`, `plan`, and language-pack rules with `BadExample`/`GoodExample` guidance and SARIF descriptors.
- `internal/slop/`: Universal anti-slop and supply-chain scanner (`SLOP-CONFLICT`, `SLOP-STUB`, `SLOP-SILENCE`, `SLOP-TEST-SKIP`, multi-line `SLOP-SWALLOW`, `SLOP-DEBUG`, `SLOP-NARRATION`, `SLOP-CONFIG-WEAKEN`, `SLOP-DUP-BLOCK`, `SLOP-MEGA-FUNC`, `DEP-LOCKFILE-DRIFT`, `DEP-UNTRUSTED-SOURCE`, and declarative `custom_rules`).
- `internal/audit/`: Full-repository tracked-file scanner (`audit`) computing a deterministic 0-100 health score and `.slophound-baseline.json` SHA256 fingerprint ratchet (`baseline create|check|status`).
- `internal/packs/`: Registry (`internal/packs/all/`) and 7 Go-native analyzers:
  - `typescript` (`TS-ANY`, `TS-EVAL`, `TS-DANGEROUS-HTML`, `TS-PUBLIC-SECRET`, `TS-UNPINNED-DEP`)
  - `python` (`PY-SHELL-INJECT`, `PY-UNSAFE-EVAL`, `PY-MUTABLE-DEFAULT`, `PY-WILDCARD-IMPORT`, `PY-FSTRING-SQL`)
  - `golang` (`go/parser` + `go/ast` function-scoped checks with line-verified fallback: `GO-SQL-SPRINTF`, `GO-PROD-PANIC`, `GO-TODO-CONTEXT`, `GO-DEFAULT-HTTP`)
  - `rust` (`RS-UNWRAP`, `RS-PLACEHOLDER`, single/multi-line `RS-UNSAFE-SAFETY`)
  - `phpvanilla` (strict-types, zero-framework rules, SQL concatenation, forward-only migrations)
  - `sqlmigrations` (`SQL-MIGRATION-IMMUTABLE`, `SQL-DESTRUCTIVE-DDL`, `SQL-SELECT-STAR`, `SQL-OFFSET-PAGINATION`)
  - `githubactions` (`GHA-SCRIPT-INJECT`, `GHA-PR-TARGET`, optional `GHA-UNPINNED-ACTION`)
- `internal/board/`, `internal/contract/`, `internal/plan/`, `internal/ledger/`: Task-board lease management with optimistic CAS claiming (`claim --next`, `--worktree`, `board cleanup-worktrees`), zero-daemon local board mode (`.slophound/board.json`, `--local`, `slophound board export-github`), self-advancing `status:blocked` wave unblocker (`ExecUnblock`), DAG contract validation, `slophound plan` (`init`/`check`/`preview`/`apply`/`unblock` with `PLAN-WAVE-COLLISION` detection), and invariant verification ledgers.
- `internal/prmeta/`: Conventional PR metadata validation, `ui_paths` screenshot/visual-proof gating, `CODEOWNERS` notices, XML-fenced `review-pack` dossiers (with `--claim` 1h CAS review locks), `review submit` (validates body, posts GitHub review, syncs labels, enforces gate), and `review-gate` 3-round convergence enforcement (`CIRCUIT-BREAKER` via `status:blocked-human`).
- `internal/hooks/`: Symlink-confined managed git hooks (`pre-commit`/`pre-push`) plus non-destructive JSON merges for Claude Code (`.claude/settings.json` `PreToolUse`/`Stop`, `.mcp.json`) and Cursor (`.cursor/mcp.json`).
- `internal/mcp/`: Zero-dependency line-delimited JSON-RPC 2.0 stdio server (`slophound mcp`) with strict workspace path confinement (`ConfineDir` and `ConfineFile`), exposing `slophound_check`, `slophound_status`, `slophound_doctor`, `slophound_context`, `slophound_review_pack`, `slophound_review_gate`, `slophound_plan_check`, `slophound_plan_preview`, `slophound_explain`, and `slophound_audit`.
- `internal/webui/`: Embedded, read-only local HTTP dashboard (`slophound ui`) bound strictly to `127.0.0.1` with strict CSP headers showing audit scores, baselines, board leases, git worktrees, and rule catalogs.
- `internal/syncer/`: Symlink-confined target-repo scaffolding and skill/persona synchronization (`slophound init`, `slophound sync`, `slophound deinit`).
- `internal/upgrade/`: Explicit `slophound update` / `slophound upgrade` (`self-update`) client using streaming `net/http` with transport + stall timeouts and live download progress bars (no flat total timeout), `--pre`/`--prerelease` channel selection, pre-extraction SHA256 verification against `checksums.txt`, traversal/symlink-rejecting archive extraction, atomic binary swap (Windows `.exe.old`), and `slophound uninstall`.

## Verification

Run `go test ./...` or `./tests/run.sh` to validate all packages, doc parity checks, and compiled binary smoke tests.
