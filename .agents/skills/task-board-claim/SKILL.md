---
name: task-board-claim
description: Use when claiming or resuming GitHub or local board issues, renewing task leases, pausing on 5h quota limits, or opening, syncing, and merging a PR.
---

# Task Board Claim & PR Lifecycle

> Prerequisite: `slophound` CLI installed (`slophound doctor` checks readiness).

Use `slophound` CLI subcommands (never re-implement lease math, label hygiene, or PR ceremonies in bash). Issue/PR refs accept `<N>`, `#N`, `owner/repo#N`, or a GitHub URL.

## 1. Status Labels & Leases
- `status:ready` — Unclaimed slice ready for work.
- `status:in-progress` — Claimed (`3h` TTL; renewed by pushes or `slophound ping`).
- `status:paused-quota` — Paused on AI usage limit (`6h` TTL; WIP pushed).
- `status:blocked` — Waiting on prerequisite `#<N>` dependencies (auto-promotes when closed).
- `status:needs-review` / `status:changes-requested` / `status:approved` / `status:blocked-human`.

## 2. Inspect, Claim & Renew
```sh
slophound status
slophound claim <ref> --type <feat|fix|refactor|docs|test> --slug <short-slug>
```
`claim` sweeps expired claims, unblocks closed-dependency issues, assigns `@me`, and creates `<type>/<N>-<slug>`. Renew active leases with `slophound ping <ref> "progress summary"`.

## 3. 5-Hour Quota Pause (`status:paused-quota`)
Never leave uncommitted WIP when hitting a usage limit:
1. Commit/push branch and open a Draft PR (`slophound pr open --draft ...` with `Refs #<N>`).
2. Record handoff: `slophound pause <ref> --completed "<done>" --next "<next>" --verification "<last check>" --pr <PR> --branch "<branch>"`.
3. Resume later with `slophound claim <ref> --resume`.

## 4. Atomic PR Lifecycle (`open`, `sync-body`, `ready`, `merge`)
1. Run `slophound pre-pr` (or `slophound run --proof-out .slophound/proof.json -- <test-cmd>`) on `HEAD`.
2. Open or update the PR (runs `pre-pr`, secret-scans, populates `## Verification` from `--proof`, and syncs `status:needs-review` on PR + `Closes #<N>` issues):
   ```sh
   slophound pr open --title "<type>(scope): <subject>" --body-file <file> --proof .slophound/proof.json
   ```
3. Refresh `## Verification` between review rounds without stale counts (defaults `SEEDS: none`, `NOT RUN: none`):
   ```sh
   slophound pr sync-body <pr-ref> --proof .slophound/proof.json
   ```
4. Promote a Draft PR after passing `pre-pr` on `HEAD` and stop (never review or merge your own PR):
   ```sh
   slophound pr ready <pr-ref> [--proof .slophound/proof.json]
   ```
5. After CI passes and `slophound review-gate <pr-ref>` passes, squash-merge, unblock dependent waves, and clean up the branch:
   ```sh
   slophound pr merge <pr-ref> [--auto-track-nits]
   ```
