---
name: slice-spec-and-verify
description: Decompose a task into small verified blocks with formal preconditions, postconditions, and invariants (100x-engineer pattern), write non-crashing tests first, and enforce the Reality Checker pre-PR gate.
---

# Slice Spec, Block Verification & Pre-PR Gate

Use this skill after claiming an issue and before writing production code, and again at the end of implementation before marking a PR `status:needs-review`.

---

## 1. Decompose Into Small Verified Blocks (`Spec Architect` Mode)

Never prompt-guess an entire multi-module change in one pass. Read the issue, task contract, and relevant `docs/*.md` files, then break the slice into **1 to 4 small blocks**.

### Six Properties Per Block
Write a concise block table in your working notes (and summarize invariants in the PR description):

| Property | What to Define Explicitly |
|---|---|
| **1. State** | Exact files, configs, schemas, or repository states touched |
| **2. Transitions** | Valid `from -> to` state moves and the single owning module |
| **3. Preconditions** | Required inputs, config defaults, path bounds, and permission/ownership checks |
| **4. Postconditions** | Created/updated artifacts, exit codes, and emitted outputs |
| **5. Invariants** | Properties that must **always** hold (e.g., idempotency, path safety, zero `eval` on untrusted data, LF line endings) |
| **6. Failure Modes** | Exact non-zero exit codes, error diagnostics, and zero-mutation rollback guarantees |

---

## 2. Stub-Backed Test-First Flow

Write tests pinning every invariant **before** full implementation:
1. Create minimal function/CLI/module stubs first so the test runner executes cleanly without syntax or missing-entrypoint crashes.
2. Run the targeted test suite (`go test ./...` or `./tests/run.sh`).
3. Confirm new tests fail on **assertions or stub errors**—never on syntax errors.
4. Keep positive boundary and adversarial regression tests alongside each block; never delete or weaken a test during implementation to force a green run.

### Mandatory High-Risk Test Coverage
- **Path & Shell Safety:** Test paths with spaces, `-` prefixes, `..` traversal, symlinks (`120000`), submodules (`160000`), and renames (`previous_filename`).
- **Untrusted Input:** Issue/PR prose and branch names containing shell metacharacters or prompt-injection payloads stay inert data.
- **Idempotency & Non-Destructive Defaults:** `init` and `sync` preserve repo-custom files unless explicitly forced.

---

## 3. Pre-PR Gate (`Reality Checker` Mode — Default Verdict: `NEEDS WORK`)

Before removing Draft status on a PR, switch mindset to `.agents/personas/reality-checker.md`.

### Banned Rationalizations
- *"It's a small change, tests aren't needed."*
- *"It should pass in CI."*
- *"I verified the logic mentally without running `go test`."*

### Required Empirical Proofs
1. **Full Check Suite:** Run `./tests/run.sh` (or `./bin/check`) **after** the very last edit. Copy actual pass counts into the PR `## Verification` block—never estimate.
2. **Diff Hygiene:** Run `git diff origin/main...HEAD` and confirm:
   - Zero stray files, secrets, `.env` values, or CRLF line endings in shell/PHP scripts;
   - Zero history-narrating comments (*"fixed bug"*, *"previously did X"*); comments explain **why** only;
   - Zero Node/npm files (`package.json`, `node_modules/`) and zero hardcoded downstream module namespaces;
   - Every block invariant (`I1..In`) maps to a passing test name in the PR description.
