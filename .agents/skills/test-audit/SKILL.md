---
name: test-audit
description: Use when pruning bloated, redundant, brittle, or obsolete tests after a major refactor, redesign, or slophound audit test-health advisory.
---

# Periodic Test-Suite Audit & Pruning

> Prerequisite: `slophound` CLI installed (`slophound doctor` checks readiness).

Run a dedicated, behavior-preserving cleanup slice whenever test runtime drifts, standalone regression files accumulate, or `slophound audit` reports test-hygiene advisories.

## 1. Baseline & Inventory
1. Run `slophound audit --format json` (or MCP `slophound_audit`) and inspect `summary.test_health`: total `test_files`, `test_to_source_ratio`, `regression_test_files`, and any advisories.
2. Run the repo test suite via `slophound run -- <test-cmd>` (or MCP `run_compressed`) to record baseline pass count and duration.
3. Rank high-leverage pruning targets:
   - Standalone `*-regression*.test.*` or per-PR test files that belong inside an owning module's main test file.
   - Slowest test files and tests with heavy mock scaffolding that only assert mock call order.
   - Brittle change-detector tests (CSS class regexes, non-contract UI copy snapshots, superseded milestone checks).
   - Empty, skipped, or dead tests (`SLOP-TEST-EMPTY`, `SLOP-TEST-SKIP`).

## 2. Consolidate & Prune Safely
1. **Merge regressions home:** Move valuable assertions from standalone `*-regression*` files into the owning module's existing test file, then delete the standalone file.
2. **Delete obsolete & tautological tests:** Remove tests whose production behavior was replaced, tests duplicated verbatim by stronger integration/contract tests, and mock-only tautologies.
3. **Keep real invariants:** Never remove tests guarding security boundaries, parsing/validation edges, state transitions, or unique bug regressions unless replaced by a cleaner test covering the same contract.
4. **Stay scoped:** Keep each pruning PR to one module or test directory (`test:` or `refactor:` branch) so independent review can verify no coverage regression occurred.

## 3. Verify Parity
1. Re-run `slophound run -- <test-cmd>` and compare pass status and wall-clock runtime against baseline.
2. Run `slophound check --dirty` (and `slophound pre-pr --lcov <file>` or `--coverprofile <file>` when coverage artifacts exist) to confirm zero findings and preserved branch coverage on production code.
3. Record before/after file counts, test counts, and runtime in PR `## Verification`.
