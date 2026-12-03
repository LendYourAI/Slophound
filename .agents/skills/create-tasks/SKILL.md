---
name: create-tasks
description: Slice an approved PLAN.md into a validated, collision-free Goldilocks task DAG (slices.json) and publish self-advancing waves to GitHub Issues.
---

# Create Parallel Task Waves from an Approved `PLAN.md`

> Prerequisite: `slophound` CLI installed (`slophound doctor` checks readiness; starter manifest: `slophound plan init`).

Triggered **only** when an approved `PLAN.md` or detailed spec exists. If requirements still have gaps, run `shape-plan` first.

## 1. Goldilocks Decomposition Rules (`slices.json`)
Write `slices.json` matching `schema/plan-manifest.v1.json` (or bootstrap via `slophound plan init`):
```json
{
  "plan_version": 1,
  "plan_title": "Feature Plan",
  "slices": [{
    "id": "S1", "title": "feat: add core types", "type": "feat", "wave": 0,
    "objective": "Add shared types", "expected_outcome": "Types compile and pass tests",
    "allowed_paths": ["src/core/**", "src/core/*_test.go"],
    "acceptance_criteria": ["Core types implemented"], "invariants": ["I1: Tests pass"]
  }]
}
```
1. **Atomic Vertical Slices (Code + Tests Together):** Every `feat`/`fix`/`refactor` slice pairs implementation and tests in `allowed_paths` (`PLAN-MISSING-TESTS` warns otherwise). Never create standalone *"Write tests"* or micro-chore slices (`PLAN-MICRO-SLICE`).
2. **Right-Sized Blast Radius:** Target **`3–12` files** and **`150–600` LOC** per slice within `.slophound.json` caps (`PLAN-TOO-LARGE` fails, `PLAN-TOO-COARSE` warns).
3. **Spine-First Waves & Disjoint `allowed_paths`:** Put shared schemas/types/migrations in **Wave 0** (`1–2` slices); fan vertical slices into **Wave 1..K** with non-overlapping `allowed_paths` across concurrent branches.

## 2. Validate, Preview & STOP
```sh
slophound plan check slices.json
slophound plan preview slices.json --format markdown
```
1. Fix every `PLAN-CONTRACT-INVALID`, `PLAN-CYCLE`, `PLAN-TOO-LARGE`, and `PLAN-WAVE-COLLISION` until `slophound plan check` exits `0`.
2. Output the `plan preview` wave schedule table and Mermaid DAG, then **STOP and wait for explicit user approval** before running `plan apply` (unless full auto-apply was explicitly requested).

## 3. Publish Self-Advancing Board Waves (After Approval)
```sh
slophound plan apply slices.json --out-map .slophound-plan-map.json
```
- Creates issues in topological order (`Wave 0` -> `Wave K`), rewriting symbolic IDs (`S1`) to `#<issue>` inside `### Task Dependencies`.
- Wave 0 starts `status:ready`; downstream slices start `status:blocked` and auto-promote via `slophound sweep`, `slophound claim`, or `slophound plan unblock`.
