# Testing

> Scope: deterministic offline test harness, temp git repos, mocked `gh` CLI testing, PHP pack tests, and empirical `TEST-41` reporting. Related: [AGENTS.md](../AGENTS.md), [architecture.md](architecture.md), [workflow.md](workflow.md).

## Rules

### Single Verification Entrypoint (`TEST-01`–`TEST-05`)

- **TEST-01 (`tests/run.sh` / `bin/check`):** Every change is verified by running `./tests/run.sh` (or `./bin/check`). `tests/run.sh` runs:
  1. LF line-ending hygiene check on `bin/`, `lib/`, `tests/`, `packs/php-vanilla/bin/`, `skills/`, `personas/`, and `.sh`/`.php` files.
  2. `sh -n` syntax validation across every POSIX shell script (`bin/slophound`, `bin/check`, `lib/*.sh`, `tests/run.sh`, `tests/cli/*.sh`).
  3. `no-node` verification (zero `package.json`, `node_modules/`, or JS lockfiles).
  4. All CLI & guardrail test suites (`tests/cli/test_*.sh`).
  5. `packs/php-vanilla` test suite (`tests/php-vanilla/run.php`) whenever `php` is available (required in CI and local verification).
- **TEST-02 (Offline & Isolated):** Tests NEVER touch live GitHub, external networks, or parent directories (`d:\Documents\Website stuff\LendYourAI`). All git tests create fresh temporary repositories via `mktemp -d` and clean up on exit.
- **TEST-03 (Mocked `gh` Harness):** Task-board tests (`sweep`, `claim`, `ping`, `pause`) prepend a temporary mock `gh` executable to `PATH` backed by deterministic JSON fixtures and an invocation log, proving pagination (`>30` branches), TTL boundary math, comment filtering, and label/assignee transitions without network access.
- **TEST-04 (Adversarial Fixtures):** Guardrail tests MUST include explicit negative/adversarial cases (symlink smuggling `120000`, submodule `160000`, renaming a protected file into an allowed directory, secret leak in diff, history-narrating comment, DAG cycle, overlapping `allowed_paths`/`protected_paths`, invalid PR metadata).
- **TEST-05 (No Weakened Assertions or Skipped Tests):** Never skip, delete, or relax a failing assertion to force a green run. Treat flaky tests as defects.

### Empirical Reporting (`TEST-41` Format)

Never report a check as passing without running it after the latest edit and reading its full output. PR descriptions MUST include this exact `## Verification` block:

```text
RAN: ./tests/run.sh
RESULT: all stages passed | FAILED at <stage>
TESTS: cli <n>/<n>, php-vanilla <n>/<n>
SEEDS: n/a
NOT RUN: <none | skipped check and reason>
```
