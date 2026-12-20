# Testing

> Scope: Verification layers, smoke checks, release distribution tests, and documentation parity gates for Slophound v0.6.1-alpha. Related: [AGENTS.md](../AGENTS.md), [architecture.md](architecture.md).

## Running the Test Suite

```sh
# Linux / macOS / WSL
./tests/run.sh

# Windows (Git Bash)
"C:\Program Files\Git\bin\bash.exe" ./tests/run.sh
```

`tests/run.sh` runs sequentially and stops on the first failure:
1. LF line-ending verification (`\r\n` permitted only on `.ps1` scripts).
2. POSIX shell syntax checks (`sh -n`) on `.sh` scripts.
3. Zero banned Node/PHP/namespace artifact checks across the Go codebase.
4. `go vet ./...`
5. `go test ./...` across all tested Go packages (`internal/rules`, `internal/audit`, `internal/webui`, `internal/board`, `internal/slop`, `internal/plan`, `internal/mcp`, `internal/hooks`, `internal/upgrade`, `internal/packs/sqlmigrations`, `internal/packs/githubactions`, `internal/packs/golang`, `internal/prmeta`, `internal/cli`, etc.).
6. Compiled Go binary smoke tests (`--version`, `doctor --repo-dir ...`, `check --repo-dir ... --staged`).

## Release & Docs Parity Tests

- `internal/cli/docs_test.go`: Validates `README.md` header logos, `<= 140`-line above-`<details>` overview, Mermaid diagram syntax (`flowchart LR` quoted labels, valid `stateDiagram-v2` transitions), authentic CLI output formatting, timeless version/changelog-free prose, zero banned marketing clichés, zero `!` in prose, Go 1.21+ docs parity (`docs/architecture.md` rule IDs), `AGENTS.md` size/line caps, `<= 500`-line / `<= 18,000`-byte Go source caps, and `0.6.1-alpha` consistency across `cli.Version`, `internal/syncer/types.go`, `internal/mcp/server.go`, `action.yml`, `install.sh`, and `install.ps1`.
- `internal/cli/dist_test.go`: Validates `install.sh` POSIX syntax and `--version` path-traversal rejection, checksum line parsing, `install.ps1` PowerShell `$PWD`-aware path resolution, `action.yml` / `.github/workflows/release.yml` safety (`windows/arm64`, `sarif`, `--pre` prerelease routing), Homebrew/Scoop manifest generation (`slophound.rb`, `slophound.json`), and `-ldflags` `Version` overridability.

## Test-Suite Hygiene & Periodic Pruning

- Extend the owning module's existing `*_test.go` (or stack test file) rather than spawning one-off `*-regression*` files per PR, and update or delete superseded tests when behavior changes (`.agents/skills/slice-spec-and-verify/SKILL.md`).
- `slophound audit` reports non-blocking `test_health` metrics (test/source counts, line ratio, and standalone `*-regression*` file inventory) tunable via `.slophound.json` `test_hygiene`; after major refactors, use `.agents/skills/test-audit/SKILL.md` to run a focused consolidation and pruning slice.
