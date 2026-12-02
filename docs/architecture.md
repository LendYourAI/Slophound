# Architecture

> Scope: directory responsibilities, POSIX `sh` core boundaries, stack-pack isolation, task-contract schema parity, and two-way sync boundaries. Related: [AGENTS.md](../AGENTS.md), [security.md](security.md), [testing.md](testing.md), [workflow.md](workflow.md).

## Directory Layout

| Path | Responsibility | Constraints |
|---|---|---|
| `bin/slophound` | Main POSIX `sh` CLI dispatcher (`init`, `sweep`, `claim`, `ping`, `pause`, `check`, `pr-meta`, `contract`, `verify`, `sync`) | Portable POSIX `sh`; sources `lib/*.sh`; exit codes `0` pass, `1` check/validation failure, `2` usage/config error |
| `bin/slophound.ps1` | Thin Windows PowerShell wrapper locating Git `sh.exe` and setting `MSYS_NO_PATHCONV=1` | Zero business logic; forwards arguments and exit status verbatim |
| `bin/check` | Single repository verification entrypoint | Delegates directly to `tests/run.sh` |
| `lib/*.sh` | Modular core libraries (`json.sh`, `config.sh`, `board.sh`, `paths.sh`, `pr_meta.sh`, `secrets.sh`, `contract.sh`, `sync.sh`) | Single responsibility per module; zero `eval` on untrusted data; zero hardcoded repo names |
| `schema/` | Canonical JSON Schemas (`task-contract.v1.json`) | Exact field parity with `lendyour.ai` Phase 1 task contracts |
| `skills/` | Canonical portable Agent Skills installed into target repos | Must stay free of proprietary target-repo internals |
| `personas/` | Canonical Cognitive Personas installed into target repos | Concise role postures and banned rationalizations |
| `packs/<stack>/` | Optional language/stack guardrail packs (starting with `packs/php-vanilla/`) | Self-contained; driven by repo config (`guardrails.config.php`); skipped gracefully if disabled |
| `templates/github/` | Distributable `.github/` issue forms, PR template, and `CODEOWNERS.example` | Copied non-destructively by `init` and `sync` |
| `.agents/`, `.claude/` | Active governance skills, personas, and Claude Code shims for developing `slophound` itself | Mirrors canonical `skills/` and `personas/` |
| `tests/` | Offline self-test suite (`run.sh`, `cli/`, `php-vanilla/`) | Zero live network dependency; isolated temp git repos and mocked `gh` |

## Core Boundaries

1. **Language-Agnostic Core:** `bin/slophound` and `lib/*.sh` require only POSIX `sh`, `git`, `gh` (for GitHub Task Board operations), standard POSIX text utilities (`awk`, `sed`, `grep`, `tr`, `sort`, `find`, `mktemp`, `sha256sum`), and stdlib Python 3 (`import json`) or `jq` for JSON manipulation. Node.js and npm are strictly excluded.
2. **Config-Driven Rules:** Repository-specific limits (`allowed_paths`, `protected_paths`, `held_paths`, `max_files`, `max_changed_lines`, `packs`, `lease_ttl_hours`, `quota_pause_ttl_hours`) live in `.slophound.json`. Stack-pack rules live in pack-specific configs such as `guardrails.config.php`.
3. **Stack-Pack Isolation:** `packs/php-vanilla/` owns all PHP `PhpToken::tokenize()`, SQL/migration, and CSS/HTML/JS checks. Core `lib/*.sh` never assumes PHP exists on the host unless `php-vanilla` is enabled.
4. **Two-Way Sync Seam:** `skills/`, `personas/`, `templates/github/`, `schema/`, `lib/`, and `packs/` are designed for clean installation and updates into downstream repositories (such as `LendYourAI/lendyourai`) without overwriting repo-custom skills (`backend-slice`, `frontend-ui`), repo `CODEOWNERS`, or repo `guardrails.config.php`.
