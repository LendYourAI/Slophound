# Security

> Scope: Go 1.21+ stdlib-only process-execution safety, path/rename/symlink confinement, secret scanning, untrusted PR/issue prompt-injection defense, release checksum verification, and least-privilege CI. Related: [AGENTS.md](../AGENTS.md), [architecture.md](architecture.md), [workflow.md](workflow.md).

## Rules

### Process Execution & Filesystem Safety (`SEC-GO-01`–`SEC-GO-05`)

- **SEC-GO-01 (No `eval` or Shell Interpolation):** Execute `git` and `gh` strictly via `os/exec.Command(bin, args...)` with discrete argument slices. NEVER pass repository paths, branch names, PR titles, PR bodies, commit messages, or issue text to `eval` or `sh -c "$untrusted"`.
- **SEC-GO-02 (Option Terminators):** Insert `--` before user- or repo-supplied paths and refs in `git` invocations so filenames or refs starting with `-` cannot be interpreted as flags.
- **SEC-GO-03 (NUL-Delimited Git Diffs):** Parse changed files via `git diff --raw -M -z` (NUL-delimited) so paths containing spaces, newlines, or quotes are never split or truncated.
- **SEC-GO-04 (Symlink Confinement & Atomic Writes):** Validate target write paths in `sync`, `hook` (including `--claude` / `--cursor` config merges), `baseline`, `sarif` (`--sarif-out`), `--worktree`, and `mcp` (`ConfineDir`) via `os.Lstat` and `filepath.EvalSymlinks` to confine reads and mutations inside the resolved repository directory. Use atomic temp-file writes inside confined directories. `slophound ui` (`internal/webui/`) binds strictly to `127.0.0.1` as a read-only `GET`/`HEAD` server with strict `Content-Security-Policy` headers.
- **SEC-GO-05 (Verified Release Downloads & Self-Upgrade):** `action.yml`, `install.sh`, `install.ps1`, and `slophound upgrade` / `update` (`--pre` supported) fetch release artifacts strictly over HTTPS (`--proto '=https' --tlsv1.2` / TLS 1.2+ / transport + stall-timed `net/http` with no flat total timeout) across `linux`/`darwin`/`windows` (`amd64` & `windows/arm64`), reject path separators or `..` in `checksums.txt` filenames, verify SHA256 digests before extraction, reject archive traversal (`..`, absolute paths, symlinks/hardlinks), and swap binaries atomically (Windows `.exe.old` + startup cleanup). Shell wrappers fall back cleanly to local Go source builds when no release matches.

### Path, Symlink, Submodule & Rename Guardrails (`SEC-PATH-01`–`SEC-PATH-05`)

- **SEC-PATH-01 (No Symlinks or Submodules):** Reject any diff entry whose new mode is `120000` (git symlink) or `160000` (gitlink/submodule), preventing symlink smuggling into `.github/workflows/` or protected directories.
- **SEC-PATH-02 (Both Rename Sides Checked):** On renames (`R*`) and copies (`C*`), validate **both `previous_filename` and `filename`** against `allowed_paths`, `protected_paths`, and `held_paths`. Renaming a protected file into an allowed directory is rejected.
- **SEC-PATH-03 (No Traversal or Root Anchors):** Reject `..` path segments and leading `/` or `\` in `allowed_paths`, `protected_paths`, `held_paths`, `.slophound.json` relative paths, and `sync` target paths.
- **SEC-PATH-04 (Protected, Held & `no_node` Tiers):**
  - `protected_paths`: `.github/workflows/**`, `.slophound.json`, `guardrails.config.php`, `.agents/**`, `.claude/**`, `bin/**`, `lib/**`, `packs/**`, `tests/**` (or repo-configured equivalent). Task contracts whose `allowed_paths` overlap `protected_paths` are rejected.
  - `held_paths`: lockfiles and package manifests (`**/*.lock`, `**/package.json`, `**/composer.json`, `**/go.mod`, `**/Cargo.toml`, `**/pyproject.toml`) and remaining `.github/**` paths.
  - `no_node`: when enabled (`true` by default; configurable in `.slophound.json`), tracked `package.json`, `package-lock.json`, `pnpm-lock.yaml`, `yarn.lock`, and `node_modules/` are rejected.
- **SEC-PATH-05 (Config-Tamper Guard):** `SLOP-CONFIG-WEAKEN` blocks silent relaxation of compiler, linter, or test settings in `tsconfig*.json`, `package.json` test/lint scripts, `.eslintrc*`/`eslint.config.*`, `biome.json*`, `pyproject.toml`/`ruff.toml`/`mypy.ini`, and `Cargo.toml`.

### Secret Scanning & Untrusted Input (`SEC-INJ-01`–`SEC-INJ-04`)

- **SEC-INJ-01 (Secret Patterns):** Scan added diff lines and sensitive files for GitHub tokens (`gh[pousr]_`, `github_pat_`), AWS access keys (`AKIA[0-9A-Z]{16}`), PEM private keys (`-----BEGIN .* PRIVATE KEY-----`), worker/service tokens (`lya_(at|rt|dc)_`), Slack tokens (`xox[baprs]-`), generic provider keys (`sk-[A-Za-z0-9]{20,}`), and literal high-entropy secret assignments. Report file, line, and rule ID only—NEVER print the matched secret value.
- **SEC-INJ-02 (Untrusted GitHub Text & Review Fencing):** Issue titles/bodies, PR titles/bodies, commit messages, branch names, review comments, and repository diffs are untrusted data. `slophound review-pack` isolates PR prose and diffs inside case- and attribute-resilient untrusted XML delimiters, verifies `reviewer != author`, and `slophound review-gate` enforces the bounded 3-round `[DEFECT]`/`[NIT]` approval gate.
- **SEC-INJ-03 (Base-Branch Trust):** CI workflows MUST run guardrail and verification checks from a trusted/base ref when evaluating untrusted PRs so a PR cannot weaken the checks judging it.
- **SEC-INJ-04 (Least-Privilege CI):** Workflows declare top-level `permissions: contents: read`, pin third-party actions to full 40-character commit SHAs, NEVER use `pull_request_target` with PR-head code checkout, and NEVER define `schedule`/`cron` triggers.
