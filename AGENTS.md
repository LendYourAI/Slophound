# AGENTS.md — Slophound Repository Rules

**Repository:** `github.com/LendYourAI/slophound` (Slophound v0.5.0-alpha)

## Workflow Skills (Load Just-In-Time)
- **Rough idea -> `PLAN.md`:** Use `.agents/skills/shape-plan/SKILL.md` (silent recon + `<= 5` `(Recommended)` questions -> `PLAN.md`, never creates issues).
- **Approved `PLAN.md` -> GitHub Issues:** Use `.agents/skills/create-tasks/SKILL.md` (`slophound plan init` -> `slices.json` -> `slophound plan check/preview/apply`, or `--local` / `slophound board export-github`).
- **Claim, Resume, Pause & PR:** Use `.agents/skills/task-board-claim/SKILL.md` (`slophound status`, `claim`, `context`, `ping`, `pause`, `pr-meta`).
- **Invariants & Verification:** Use `.agents/skills/slice-spec-and-verify/SKILL.md` and `.agents/skills/independent-pr-review/SKILL.md` (`slophound review submit` / `review-gate`).

## Engineering Stack & Constraints
- **Go 1.21+ standard library only:** Zero third-party `require` dependencies in `go.mod`.
- **Single source of truth for agent assets:** Canonical personas live under `.agents/personas/`, core workflow skills under `.agents/skills/`, and stack-specific skills under `packs/<stack>/skills/`. Never duplicate top-level `skills/` or `personas/`.
- **Zero banned runtimes/artifacts:** No Node/npm artifacts (`package.json`, `node_modules/`), zero `.php` files, and zero hardcoded downstream project namespaces inside Slophound core packages.
- **Safety (`SEC-GO-01`..`SEC-GO-05`):** Execute external binaries strictly via `exec.Command(bin, args...)` with `--` option terminators, parse git diffs via NUL-delimited `--raw -M -C -z`, confine workspace paths via `os.Lstat` + `filepath.EvalSymlinks` (`sync`, `hook`, `mcp`), verify SHA256 before archive extraction in `slophound upgrade`, and inspect Go code via `go/parser` + `go/ast` matched against diff lines.
- **Line endings:** LF (`\n`) on `.go`, `.sh`, `.md`, `.yml`, `.yaml`, and `.json`; CRLF on `*.ps1` scripts.

## Required Verification Before Marking Ready
1. Run full suite: `bash ./tests/run.sh` (on Windows Git Bash: `"C:\Program Files\Git\bin\bash.exe" ./tests/run.sh`), ensuring `go vet ./...`, all `go test -count=1 ./...` packages, LF/POSIX checks, and binary smoke tests pass.
2. Self-check branch diff: `go run ./cmd/slophound check --base origin/main --head HEAD --skip-paths --format text` (`findings=0`); enforce `min_version` and `doctor` checks (`slophound upgrade` / `slophound sync`).
3. Validate PR metadata: `slophound pr-meta --title ... --branch ... --base origin/main --head HEAD --body-file -`.
4. Run an isolated independent review via `.claude/agents/independent-pr-reviewer.md` (`independent-pr-reviewer`) under the bounded 3-round protocol (`.agents/skills/independent-pr-review/SKILL.md`), submit with `slophound review submit`, and verify `slophound review-gate <PR> --repo LendYourAI/slophound` exits `0` (`PASS`) before squash-merging to `main`.
