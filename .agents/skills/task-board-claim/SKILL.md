---
name: task-board-claim
description: Use when claiming or resuming GitHub or local board issues, renewing task leases, pausing on 5h quota limits, or opening a PR for review.
---

# Task Board Claim & Handoff

> Prerequisite: `slophound` CLI installed (`slophound doctor` checks readiness).

Use `slophound` CLI subcommands (Go-native sweep, lease math, and branch creation—never re-implement manually in bash). Issue/PR refs accept `<N>`, `#N`, `owner/repo#N`, or a GitHub URL.

## 1. Status Labels & Leases
- `status:ready` — Unclaimed slice ready for work.
- `status:in-progress` — Claimed (`3h` TTL; renewed by pushes or `slophound ping`).
- `status:paused-quota` — Paused on AI usage limit (`6h` TTL; WIP pushed).
- `status:blocked` — Waiting on prerequisite `#<N>` dependencies (auto-promotes when all `#<N>` close).
- `status:needs-review` / `status:changes-requested` / `status:approved` / `status:blocked-human`.

## 2. Inspect, Claim & Renew
```sh
slophound status
slophound claim <ref> --type <feat|fix|refactor|docs|test> --slug <short-slug>
```
`claim` sweeps expired `in-progress`/`paused-quota` leases, promotes closed-dependency `status:blocked` issues, assigns `@me`, posts `Claimed-By:`, and creates `<type>/<N>-<slug>`. Never steal an active claim or claim a `status:blocked` issue.
- **Keep lease alive (>2h work without a push):**
  ```sh
  slophound ping <ref> "active progress summary"
  ```

## 3. 5-Hour Quota Pause (`status:paused-quota`)
Never leave local uncommitted WIP when hitting a usage limit:
1. Commit dirty changes and push branch; open/update a Draft PR referencing `Refs #<N>`.
2. Record handoff checkpoint via CLI:
   ```sh
   slophound pause <ref> --completed "<done>" --next "<next>" --verification "<last check>" --pr <PR> --branch "<branch>"
   ```
3. Resume later with `slophound claim <ref> --resume`.

## 4. Open PR for Independent Review (`status:needs-review`)
1. Rebase/sync cleanly with `origin/main` and pass `slophound check --base origin/main --head HEAD --format text` plus the project test suite.
2. Fill `.github/pull_request_template.md` (`Closes #<N>` and empirical `## Verification` output) and validate metadata:
   ```sh
   slophound pr-meta --title "<type>(scope): <subject>" --branch "<branch>" --base origin/main --head HEAD --body-file -
   ```
3. Mark PR ready (`gh pr ready`), add label `status:needs-review` on both PR and issue, and stop. Never review or merge your own PR.
