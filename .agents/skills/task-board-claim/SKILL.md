---
name: task-board-claim
description: Claim a task from the GitHub Task Board, sweep stale/expired claims without relying on idle GitHub Actions cron jobs, send lease heartbeats, pause cleanly on 5-hour quota windows, and open a linked PR.
---

# Task Board Claim, Heartbeat & Handoff Skill

Use this skill whenever starting work from the GitHub Task Board, extending an active claim, pausing due to an AI usage limit (such as a 5-hour quota window), or opening/updating a pull request.

## 1. Status Labels & Lease Windows

| Label | Meaning | Lease Window (TTL) | What Counts as Activity |
|---|---|---|---|
| `status:ready` | Unclaimed slice ready for pickup | — | — |
| `status:in-progress` | Actively worked by one assignee | **3 hours** | Commit pushed to the linked branch, `Claimed-By:` claim comment, or `/ping` heartbeat comment |
| `status:paused-quota` | Paused on AI usage cap (e.g., 5h window) with WIP pushed | **6 hours** | `Status: status:paused-quota` handoff comment + WIP Draft PR push |
| `status:needs-review` | Non-draft PR with passing checks awaiting separate AI review | — | — |
| `status:changes-requested` | Separate AI or human review requested fixes | **3 hours** once resumed | Follow-up commit push |

---

## 2. Step-by-Step Claim Procedure (Includes Client-Side Stale-Lease Sweep)

GitHub automatically disables scheduled `cron` workflows when a repository sits idle. To keep the board self-healing with **zero cron dependency**, every claim run sweeps expired claims first via `gh` (or `bin/slophound claim` once installed).

### Step 1 — Sweep Expired `in-progress` and `paused-quota` Issues
1. List active claimed issues:
   ```bash
   gh issue list --label "status:in-progress" --json number,title,assignees,comments
   gh issue list --label "status:paused-quota" --json number,title,assignees,comments
   ```
2. For each issue `<N>`, compute the latest valid lease-heartbeat timestamp as the newer of:
   - The latest issue comment `createdAt` whose body contains `Claimed-By:`, `/ping`, or `Status: status:paused-quota` (ignore unrelated chatter), **and**
   - The tip commit timestamp on any remote branch matching `*/<N>-*` (using `--paginate` so repositories with >30 branches are checked completely):
     ```bash
     gh api --paginate "repos/:owner/:repo/branches" --jq '.[] | select(.name | test("/<N>-")) | .name'
     gh api "repos/:owner/:repo/commits/<branch-name>" --jq '.commit.committer.date'
     ```
3. If the latest valid heartbeat is older than **3 hours** (`status:in-progress`) or **6 hours** (`status:paused-quota`):
   - Post an audit comment preserving any existing WIP branch/Draft PR reference:
     ```bash
     gh issue comment <N> --body "Lease expired after inactivity (> TTL with no branch push or /ping). Returning to status:ready. Prior WIP branch/PR (if any) remains available for reference."
     ```
   - Remove stale assignees and swap the label back to `status:ready`:
     ```bash
     gh issue edit <N> --remove-label "status:in-progress,status:paused-quota" --add-label "status:ready" --remove-assignee "<stale-login>"
     ```

### Step 2 — Select & Claim a `status:ready` Issue
1. Inspect available tasks:
   ```bash
   gh issue list --label "status:ready" --json number,title,labels,assignees
   ```
2. Re-fetch the target issue (`gh issue view <N> --json assignees,labels,body`) immediately before claiming to confirm `assignees` is empty and `status:ready` is still set. **Never steal an active, non-expired claim.**
3. Assign the current GitHub user and transition labels:
   ```bash
   gh issue edit <N> --add-assignee "@me" --remove-label "status:ready" --add-label "status:in-progress"
   ```
4. Create the working branch from an up-to-date `origin/main` using one of the allowed prefixes (`feat`, `fix`, `refactor`, `perf`, `test`, `docs`, `build`, `ci`, `chore`, `revert`, ≤60 chars):
   ```bash
   git fetch origin main
   git checkout -b <type>/<N>-<short-kebab-slug> origin/main
   ```
5. Post the structured claim comment on the issue:
   ```text
   Claimed-By: @<github-login> (<agent-tool>)
   Branch: <type>/<N>-<short-kebab-slug>
   Lease-Expires: <UTC-ISO8601 +3h>
   ```

---

## 3. Long-Running Tasks & Heartbeats (`/ping`)

- Pushing commits (`git push -u origin <branch>`) to a linked Draft PR is the preferred heartbeat because it backs up work remotely.
- If deep investigation or local verification runs **> 2 hours** without a push, post a heartbeat comment on the issue:
  ```bash
  gh issue comment <N> --body "/ping — active: <one-line summary of current progress>"
  ```

---

## 4. Handling 5-Hour AI Quota / Usage Windows (`status:paused-quota`)

If you hit an AI subscription usage window mid-task, **never leave uncommitted local-only work**:

1. Stage changed files explicitly by path (`git status`), commit clean WIP, and push to the branch.
2. Open or update a **Draft PR** referencing the issue (`Refs #<N>` so partial WIP cannot prematurely close the issue).
3. Switch the issue label and post the handoff checkpoint:
   ```bash
   gh issue edit <N> --remove-label "status:in-progress" --add-label "status:paused-quota"
   gh issue comment <N> --body "Status: status:paused-quota (hold extended +6h to <UTC-ISO8601 +6h>)
   Branch / Draft PR: <type>/<N>-<slug> (#<PR>)
   Completed: <files/invariants done>
   Next Step: <exact next step>
   Verification State: <last check output>"
   ```

---

## 5. Moving to `status:needs-review`

Once implementation passes `slice-spec-and-verify` (`Reality Checker` sign-off + verification suite):
1. Ensure branch is up to date with `origin/main` (`git fetch origin main && git rebase origin/main` or clean `git merge origin/main`, then re-run checks).
2. Populate `.github/pull_request_template.md` (`Closes #<N>` + complete `## Verification` block), mark the PR ready (`gh pr ready`), and apply `status:needs-review` on both the PR and Issue:
   ```bash
   gh pr edit <PR> --add-label "status:needs-review"
   gh issue edit <N> --remove-label "status:in-progress,status:paused-quota" --add-label "status:needs-review"
   ```
3. **Hard Stop:** The authoring session **never** reviews, approves, or merges its own PR. A separate AI review session (`independent-pr-review`) audits and approves it first.
