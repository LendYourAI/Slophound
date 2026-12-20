---
name: slice-spec-and-verify
description: Use when building a claimed slice, decomposing work into verified invariants, adding regression tests, or running the pre-PR verification gate.
---

# Slice Spec, Verification & Pre-PR Gate

> Prerequisite: `slophound` CLI installed (`slophound doctor` checks readiness).

Use after claiming an issue and again before marking a PR `status:needs-review`.

## 1. Decompose Into 1–4 Verified Blocks (`Spec Architect`)
Define all six properties per block before coding:
1. **State:** Exact files, schemas, or states touched.
2. **Transitions:** Valid `from -> to` moves and single owning module.
3. **Preconditions:** Required inputs, defaults, path bounds, and auth checks.
4. **Postconditions:** Artifacts written, exit codes, and outputs emitted.
5. **Invariants:** Properties that always hold (idempotency, confinement, clean line endings).
6. **Failure Modes:** Exact non-zero exit codes and zero-partial-mutation guarantees.

## 2. Test-First Verification Loop
1. Add minimal function/CLI stubs and write positive + adversarial tests first.
2. Run the repo test suite; confirm tests fail on assertions, not syntax.
3. Implement cleanly until green; cover error/boundary branches and never weaken assertions.
4. Always test high-risk edges: space/`-`/`..` paths, symlinks (`120000`), real `os.Symlink` + parent-symlink + abs-path confinement for file ops, CLI `--flag=val`/`""`/missing-value matrices, submodules (`160000`), renames (`previous_filename`), untrusted PR strings, and `init`/`sync` idempotency.
5. **Keep test suites lean and current:**
   - **Extend owning suites:** Add new cases to the owning module's existing test file instead of spawning one-off `*-regressions.test.*` or per-PR test files.
   - **Update or delete obsolete tests:** When behavior is changed or replaced, rewrite or remove superseded tests—never leave dead assertions or pile redundant tests beside stale ones.
   - **Test contracts, not churn:** Assert observable behavior and invariants; skip unit tests for trivial wiring, static copy/CSS class regexes, or mock-only tautologies, and never commit skipped/empty test blocks (`SLOP-TEST-SKIP`, `SLOP-TEST-EMPTY`).

## 3. Pre-PR Gate (`Reality Checker` — Default: `NEEDS WORK`)
Never skip checks based on intuition. Before removing Draft / requesting review:
- Run the repo test suite and `slophound pre-pr` (or `slophound check` + `slophound pr-meta` with `--proof` / coverage via `--coverprofile` or `--lcov`) **after the final edit** and paste verbatim metrics into PR `## Verification`.
- For UI/frontend changes, attach empirical headless browser / Playwright verification (concrete viewports such as `1440x900` & `390x844` + `0` console/CSP errors, overflow, and contrast/a11y checks) or screenshots.
- Inspect `git diff origin/main...HEAD`: zero secrets, clean line endings, zero narration comments (*"fixed bug"*), zero stubs/slop, and every invariant (`I1..In`) mapped to a passing test.
