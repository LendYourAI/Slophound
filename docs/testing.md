# Testing

> Scope: Go 1.21+ unit/race suite, repository hygiene & smoke verification (`tests/run.sh`), offline mocked `git`/`gh` harnesses, adversarial fixtures, and empirical `TEST-41` reporting. Related: [AGENTS.md](../AGENTS.md), [architecture.md](architecture.md), [workflow.md](workflow.md).

## Rules

### Single Verification Entrypoint (`TEST-01`–`TEST-05`)

- **TEST-01 (`go test` & `tests/run.sh` / `bin/check`):** Every change is verified after the last edit using:
  1. `go vet ./...`
  2. `go test -race ./...` (CI on Linux; locally `go test -count=1 ./...` when `CGO_ENABLED=0`)
  3. `./tests/run.sh` (or `./bin/check`), which executes:
     - LF line-ending hygiene checks across `bin/`, `tests/`, `skills/`, `personas/`, `templates/`, `packs/`, `cmd/`, `internal/`, `schema/`, and all `.sh`, `.go`, `.md`, `.yml`, `.yaml` files (`.ps1` and binary images excluded per `.gitattributes`);
     - `sh -n` syntax validation across `bin/slophound`, `bin/check`, `tests/run.sh`, `install.sh`, and any `.sh` scripts;
     - `no-node`, zero `.php` source files, and zero hardcoded `LendYourAi\Modules` namespace checks;
     - `go vet ./...` and `go test -count=1 ./...` (with `-race` when CGO + `gcc` are present);
     - Compiled Go binary smoke tests (`--version`, `doctor`, and `check --staged`).
- **TEST-02 (Offline & Isolated):** Tests NEVER touch live GitHub, external networks, or sibling directories (`d:\Documents\Website stuff\LendYourAI`). All git and filesystem tests use `t.TempDir()` or `mktemp -d` and clean up on exit.
- **TEST-03 (Mocked `gh` / `git` Harness):** Task-board and `review-pack` tests (`internal/board`, `internal/prmeta`) inject a fake `board.Runner` backed by deterministic JSON fixtures and call logs, proving pagination (`>30` branches), TTL boundary math, comment filtering, `reviewer != author` enforcement, and label/assignee transitions without network access.
- **TEST-04 (Adversarial Fixtures & Docs Checks):**
  - Guardrail tests (`internal/gitdiff`, `internal/secrets`, `internal/slop`, `internal/packs/*`, `internal/contract`) pin negative/adversarial cases (symlink smuggling `120000`, submodule `160000`, rename smuggling, secret leaks, slop suppressions, language-pack traps, DAG cycles, overlapping `allowed_paths`/`protected_paths`, invalid PR metadata) using `linguist-vendored` `.txt` fixtures under `testdata/`.
  - `internal/cli/docs_test.go` verifies `README.md` banner assets, `mermaid` blocks, copy-ban compliance, and accurate v0.2 documentation across `AGENTS.md` and `docs/*.md`.
- **TEST-05 (No Weakened Assertions or Skipped Tests):** Never skip, delete, or relax a failing assertion to force a green run. Treat flaky tests as defects.

### Empirical Reporting (`TEST-41` Format)

Never report a check as passing without running it after the latest edit and reading its full output. PR descriptions MUST include this exact `## Verification` block:

```text
RAN: go vet ./... && go test -count=1 ./... && ./tests/run.sh
RESULT: all stages passed | FAILED at <stage>
TESTS: <go package summary>, smoke passed
SEEDS: n/a
NOT RUN: <none | skipped check and reason>
```
