---
name: slice-spec-and-verify
description: Decompose a slice into small verified blocks with explicit invariants, run test-first verification, and enforce the Reality Checker pre-PR gate.
---

# Slice Spec, Verification & Pre-PR Gate

Use after claiming an issue and again before marking a PR `status:needs-review`.

## 1. Decompose Into 1–4 Verified Blocks (`Spec Architect`)
Define all six properties per block before coding:
1. **State:** Exact files, schemas, or states touched.
2. **Transitions:** Valid `from -> to` moves and single owning module.
3. **Preconditions:** Required inputs, defaults, path bounds, and auth checks.
4. **Postconditions:** Artifacts written, exit codes, and outputs emitted.
5. **Invariants:** Properties that always hold (idempotency, confinement, LF endings).
6. **Failure Modes:** Exact non-zero exit codes and zero-partial-mutation guarantees.

## 2. Test-First Verification Loop
1. Add minimal function/CLI stubs and write positive + adversarial tests first.
2. Run `go test ./...` / `./tests/run.sh`; confirm tests fail on assertions, not syntax.
3. Implement cleanly until green; never weaken assertions to pass.
4. Always test high-risk edges: space/`-`/`..` paths, symlinks (`120000`), submodules (`160000`), renames (`previous_filename`), untrusted PR strings, and `init`/`sync` non-destructive idempotency.

## 3. Pre-PR Gate (`Reality Checker` — Default: `NEEDS WORK`)
Never skip checks based on intuition. Before removing Draft / requesting review:
- Run `./tests/run.sh` (or repo check suite) **after the final edit** and paste verbatim metrics into PR `## Verification`.
- Inspect `git diff origin/main...HEAD`: zero secrets, zero CRLF in scripts/Go, zero narration comments (*"fixed bug"*), zero Node/downstream namespaces, and every invariant (`I1..In`) mapped to a passing test.
