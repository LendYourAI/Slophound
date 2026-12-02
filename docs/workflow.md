# Workflow

> Scope: GitHub Task Board lifecycle, client-side stale-lease sweeps (zero cron), 5-hour quota pause handoffs, conventional branches/commits, protected paths, Go 1.21+ pre-PR checks, and Hybrid 5C independent AI PR review. Related: [AGENTS.md](../AGENTS.md), [security.md](security.md), [testing.md](testing.md).

## Rules

### GitHub Task Board & Self-Healing Leases (`FLOW-01`–`FLOW-07`)

- **FLOW-01 (Status Labels):** Issues progress across:
  `status:ready` -> `status:in-progress` (3h TTL) / `status:paused-quota` (6h TTL) -> `status:needs-review` -> `status:changes-requested` / `status:approved` -> `status:done`.
- **FLOW-02 (Zero-Cron Stale-Lease Sweep):** GitHub disables scheduled `cron` workflows on idle repositories. Therefore `slophound` workflows contain zero `cron` triggers, and every `slophound claim` (or explicit `slophound sweep`) first inspects all open `status:in-progress` (3h TTL) and `status:paused-quota` (6h TTL) issues via `gh`.
- **FLOW-03 (Heartbeat Timestamp Calculation):** For an active issue `#<N>`, the latest valid heartbeat is the newer of:
  1. The latest issue comment `createdAt` whose body contains `Claimed-By:`, `/ping`, or `Status: status:paused-quota` (ignoring unrelated comments); and
  2. The `.commit.committer.date` timestamp of any remote branch matching `*/<N>-*` (retrieved via `gh api --paginate`).
  If older than the TTL, `sweep` posts an expiry comment preserving any WIP branch/PR reference, removes stale assignees, and resets the label to `status:ready`. `slophound status` surfaces active issues, remaining TTLs, and PRs awaiting review.
- **FLOW-04 (Atomic Claim & Branch Naming):** Confirm the target issue is unassigned and `status:ready`, assign `@me`, swap label to `status:in-progress`, post a `Claimed-By:` comment (`Branch:`, `Lease-Expires:`), and branch from `origin/main` matching:
  `^(feat|fix|refactor|perf|test|docs|build|ci|chore|revert)/([0-9]+-)?[a-z0-9]+(-[a-z0-9]+)*$` (≤60 chars).
- **FLOW-05 (Heartbeats & 5-Hour Quota Pause):** Pushing commits or running `slophound ping <N>` refreshes the 3h lease. On an AI usage window, run `slophound pause <N>` after pushing WIP to a Draft PR (`Refs #<N>`), extending the hold to 6h under `status:paused-quota`.
- **FLOW-06 (Conventional Commits & PR Titles):** Format commit subjects and PR titles as `type(scope): imperative subject` or `type: imperative subject` (≤72 chars, no trailing period). Feature and fix PRs link their issue (`Closes #<N>` or `Refs #<N>`), validated by `slophound pr-meta`.
- **FLOW-07 (Protected `main` & `CODEOWNERS`):** Never commit or push feature work directly to `main`. Changes to `.github/`, `.agents/`, `.claude/`, `AGENTS.md`, `CLAUDE.md`, `bin/`, `cmd/`, `internal/`, `schema/`, `skills/`, `personas/`, `packs/`, `templates/`, or `docs/` require human co-owner review via `.github/CODEOWNERS`.

### Hybrid 5C Independent AI PR Review (`FLOW-08`–`FLOW-12`)

- **FLOW-08 (Strict Author Separation, `reviewer != author`):** Once `go vet ./...`, `go test ./...`, and `./tests/run.sh` pass and the PR is marked Ready (`status:needs-review`), a **completely separate AI session with zero shared conversation history** audits the PR via `.agents/skills/independent-pr-review/SKILL.md` and `slophound review-pack <PR>`. An AI session never reviews or approves its own PR.
- **FLOW-09 (Mode A & Mode B):**
  - **Mode A (Peer / Isolated Subagent, Default):** A separate session runs `/review-pr <PR>` (or an isolated subagent), builds a fenced dossier with `slophound review-pack <PR>`, runs `go test ./...` and `./tests/run.sh` empirically, and submits `gh pr review <PR> --approve` or `--request-changes`. When running under the same GitHub login that opened the PR (where GitHub returns `422` on self-approval), submit via `gh pr review <PR> --comment --body-file <file>` and set `status:approved` or `status:changes-requested`.
  - **Mode B (Optional Automated Action):** A dormant `.github/workflows/ai-pr-review.yml.example` triggered on `status:needs-review` can be enabled when a dedicated reviewer token/key is configured.
- **FLOW-10 (Structured Review Contract):** Reviews report findings sorted by `BLOCKER`, `MAJOR`, `MINOR` with `file:line`, rule/craft ID, concrete problem/exploit path, and actionable fix, plus `**Verdict:** APPROVE | REQUEST_CHANGES` and `**Checked Head:** <sha>`.
- **FLOW-11 (Resolution Loop):** Fix every `BLOCKER` and `MAJOR` finding, re-run `go vet ./...`, `go test ./...`, and `./tests/run.sh`, push, and re-run independent review until `APPROVE` (`status:approved`). Escalate to human co-owners if unresolved after 3 rounds.
- **FLOW-12 (Squash-Merge):** Human co-owners squash-merge PRs once CI checks pass, `status:approved` is set, and `CODEOWNERS` requirements are satisfied, then mark the linked issue `status:done`.
