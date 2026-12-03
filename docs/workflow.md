# Workflow

> Scope: GitHub Task Board lifecycle, client-side stale-lease sweeps (zero cron), 5-hour quota pause handoffs, conventional branches/commits, protected paths, Go 1.21+ pre-PR checks, and Hybrid 5C independent AI PR review. Related: [AGENTS.md](../AGENTS.md), [security.md](security.md), [testing.md](testing.md).

## Rules

### GitHub Task Board & Self-Healing Leases (`FLOW-01`–`FLOW-07`)

- **FLOW-01 (Status Labels):** Issues and PRs progress across:
  `status:ready` -> `status:in-progress` (3h TTL) / `status:paused-quota` (6h TTL) -> `status:needs-review` -> `status:changes-requested` / `status:approved` / `status:blocked-human` -> `status:done`.
- **FLOW-02 (Zero-Cron Stale-Lease Sweep & Local Board Mode):** GitHub disables scheduled `cron` workflows on idle repositories. Therefore `slophound` workflows contain zero `cron` triggers, and every `slophound claim` (or explicit `slophound sweep`) first inspects all open `status:in-progress` (3h TTL) and `status:paused-quota` (6h TTL) issues via `gh`. For offline/solo workflows, pass `--local` (or set `"board_mode": "local"` in `.slophound.json`) to store tasks in `.slophound/board.json` (`slophound plan init` -> `plan apply --local`, `board done`), and promote them later via `slophound board export-github`.
- **FLOW-03 (Heartbeat Timestamp & Resume Context):** For an active issue `#<N>`, the latest valid heartbeat is the newer of:
  1. The latest issue comment `createdAt` whose body contains `Claimed-By:`, `/ping`, or `Status: status:paused-quota` (ignoring unrelated comments); and
  2. The `.commit.committer.date` timestamp of any remote branch matching `*/<N>-*` (retrieved via `gh api --paginate`).
  If older than the TTL, `sweep` posts an expiry comment preserving any WIP branch/PR reference, removes stale assignees, and resets the label to `status:ready`. `slophound status` surfaces active issues, remaining TTLs, and PRs awaiting review, while `slophound context` prints a `<350`-token resume briefing for the active branch and task.
- **FLOW-04 (Atomic Claim & Branch Naming):** Confirm the target issue is unassigned and `status:ready`, assign `@me`, swap label to `status:in-progress`, post a `Claimed-By:` comment (`Branch:`, `Lease-Expires:`), and branch from `origin/main` matching:
  `^(feat|fix|refactor|perf|test|docs|build|ci|chore|revert)/([0-9]+-)?[a-z0-9]+(-[a-z0-9]+)*$` (≤60 chars).
- **FLOW-05 (Heartbeats & 5-Hour Quota Pause):** Pushing commits or running `slophound ping <N>` refreshes the 3h lease. On an AI usage window, run `slophound pause <N>` after pushing WIP to a Draft PR (`Refs #<N>`), extending the hold to 6h under `status:paused-quota`.
- **FLOW-06 (Conventional Commits & PR Titles):** Format commit subjects and PR titles as `type(scope): imperative subject` or `type: imperative subject` (≤72 chars, no trailing period). Feature and fix PRs link their issue (`Closes #<N>` or `Refs #<N>`), validated by `slophound pr-meta`.
- **FLOW-07 (Protected `main` & `CODEOWNERS`):** Never commit or push feature work directly to `main`. Changes to `.github/`, `.agents/`, `.claude/`, `AGENTS.md`, `CLAUDE.md`, `bin/`, `cmd/`, `internal/`, `schema/`, `packs/`, `templates/`, or `docs/` require human co-owner review via `.github/CODEOWNERS`.

### Hybrid 5C Bounded 3-Round AI PR Review (`FLOW-08`–`FLOW-12`)

- **FLOW-08 (Strict Author Separation, `reviewer != author`):** Once `go vet ./...`, `go test ./...`, and `./tests/run.sh` pass and the PR is marked Ready (`status:needs-review`), a **completely separate AI session with zero shared conversation history** audits the PR via `.agents/skills/independent-pr-review/SKILL.md` and `slophound review-pack <PR>`. An AI session never reviews or approves its own PR.
- **FLOW-09 (Mode A & Mode B):**
  - **Mode A (Peer / Isolated Subagent, Default):** A separate session runs `/review-pr <PR>` (or an isolated subagent), builds a fenced dossier with `slophound review-pack <PR>`, runs `go test ./...` and `./tests/run.sh` empirically, and submits via `slophound review submit <PR> --body-file <file>` (or `gh pr review` + label sync + `review-gate`). When running under the same GitHub login that opened the PR (where GitHub returns `422` on self-approval), `review submit` posts a review comment and updates `status:approved`, `status:changes-requested`, or `status:blocked-human`.
  - **Mode B (Optional Automated Action):** A dormant `.github/workflows/ai-pr-review.yml.example` triggered on `status:needs-review` can be enabled when a dedicated reviewer token/key is configured.
- **FLOW-10 (Strict Two-Class Review Contract):** Reviews report findings sorted into **`[DEFECT]`** (`BUG`, `SECURITY`, `SPEC-DRIFT`, `TEST-GAP`) and **`[NIT]`** (`STYLE`, max 3), citing `file:line`, rule ID, failure/exploit path, and fix, plus `**Verdict:** APPROVE | REQUEST_CHANGES` and `**Checked Head:** <sha>`. Any `>= 1 [DEFECT]` requires `REQUEST_CHANGES` (never `APPROVE`). Every `[NIT]` must be fixed in-branch or logged with `Tracked-In: #<N>` before merge.
- **FLOW-11 (Bounded 3-Round Convergence & `review-gate`):** Round 1 runs a full audit; Round 2 applies Scope Lock (never invent new `[NIT]`s on untouched Round 1 lines); Round 3 is final. If any `[DEFECT]` still remains after 3 completed rounds, trip the circuit breaker (`status:blocked-human`) and tag `@CODEOWNERS` instead of entering Round 4. Before squash-merge, `slophound review-gate <PR>` mechanically enforces `Checked Head == headRefOid`, `APPROVE`, `0 [DEFECT]`, `Tracked-In` coverage for any `[NIT]`, and round count `<= 3`.
- **FLOW-12 (Squash-Merge):** Human co-owners squash-merge PRs once CI checks and `slophound review-gate` pass, `status:approved` is set, and `CODEOWNERS` requirements are satisfied, then mark the linked issue `status:done`.
