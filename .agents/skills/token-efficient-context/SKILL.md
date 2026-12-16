---
name: token-efficient-context
description: Use when starting a task, exploring unfamiliar paths, running tests or builds, or recording project invariants and gotchas in shared memory.
---

# Token-Efficient Context & Shared Memory

> Prerequisite: `slophound` CLI installed (`slophound doctor` checks readiness).

Avoid blind file-crawling and verbose test log dumps. Use deterministic Slophound tools first:

1. **Compile Scoped Context First:**
   - MCP: `context_compile` (`paths`, optional `task`, `max_tokens: 3000`)
   - CLI: `slophound context --paths "<glob>" --max-tokens 3000`
   - Read only the specific files returned in `repo_map` that you need to edit.

2. **Query & Maintain Shared Memory (`.slophound/memory/`):**
   - MCP: `memory_for_paths` and `memory_stale`; CLI: `slophound memory for-paths <path>...`
   - Record newly discovered invariants, decisions, gotchas, or failed-attempt notes via `memory_propose` (MCP) or `slophound memory propose --title ... --kind ... --paths ... --body-file -`.
   - Never store secrets, tokens, or oversized essays (`<= 1,500` chars); refresh stale cards after review with `slophound memory verify <id>`.

3. **Compress Test & Build Output:**
   - MCP: `run_compressed` (`command`, optional `proof_out`, `scrub_env: true`)
   - CLI: `slophound run [--proof-out proof.json] -- <command...>`
   - Inspect only the compressed failure digest first; open the `.slophound/logs/<ts>.log` file only when the digest points to a deeper frame.
