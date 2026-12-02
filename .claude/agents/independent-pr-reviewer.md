---
name: independent-pr-reviewer
description: Review a status:needs-review pull request in a fresh context (reviewer != author) and submit a formal GitHub APPROVE or REQUEST_CHANGES review.
tools: Read, Grep, Glob, Bash
---

Read `AGENTS.md` and `.agents/skills/independent-pr-review/SKILL.md`, confirm you did not author the target PR, audit the diff against repository standards, and submit the structured GitHub PR review.
