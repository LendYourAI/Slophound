---
name: create-tasks
description: Slice an approved PLAN.md into a validated, collision-free Goldilocks task DAG (slices.json) and publish self-advancing waves to GitHub Issues.
---

# Create Parallel Task Waves from an Approved `PLAN.md`

Triggered **only** when an approved `PLAN.md` or detailed spec exists. If requirements still have major gaps, run `shape-plan` first.

## 1. Goldilocks Decomposition Rules (`slices.json`)
Write a manifest conforming to `schema/plan-manifest.v1.json` (`plan_version: 1`, `plan_title`, `source_plan`, `slices[]` with symbolic IDs `"S1"`, `"S2"`, ...):
1. **Atomic Vertical Slices (Code + Tests Together):** Every `feat`, `fix`, or `refactor` slice must pair implementation and its own tests in `allowed_paths` (`PLAN-MISSING-TESTS` warns otherwise) and leave `main` green. Never create standalone *"Write tests"* or micro-chore slices (`PLAN-MICRO-SLICE`).
2. **Right-Sized Blast Radius:** Target **`3–12` files** and **`150–600` LOC** per slice (`15–45` min single-agent session)—within `.slophound.json` `max_files` / `max_changed_lines` (`PLAN-TOO-LARGE` fails, `PLAN-TOO-COARSE` warns).
3. **Spine-First Waves:** Put shared types, schemas, contracts, or migrations into **Wave 0** (`1–2` slices); fan out vertical feature slices into **Wave 1..K**.
4. **Disjoint Parallel `allowed_paths`:** Concurrent slices (including across waves with no dependency path) MUST NOT have overlapping `allowed_paths`, so parallel agents never merge-conflict. Keep `.agents/**`, `.github/**`, and test harnesses out unless scoped.

## 2. Validate & Preview via CLI (Mandatory Before Creating Issues)
```sh
slophound plan check slices.json
slophound plan preview slices.json --format markdown
```
1. Fix every `PLAN-CONTRACT-INVALID`, `PLAN-CYCLE`, `PLAN-TOO-LARGE`, and `PLAN-WAVE-COLLISION` (extract shared files into a Wave 0 spine slice or add a dependency edge) until `slophound plan check` exits `0`.
2. Show the wave schedule table and Mermaid DAG from `plan preview` for confirmation (unless full auto-apply was requested).

## 3. Publish Self-Advancing Board Waves
```sh
slophound plan apply slices.json --out-map .slophound-plan-map.json
```
- Creates issues in topological order (`Wave 0` -> `Wave K`), rewriting symbolic IDs (`S1`) to `#<issue>` inside `### Task Dependencies`.
- Wave 0 slices start as `status:ready`; downstream slices start as `status:blocked` and auto-promote via `slophound sweep`, `slophound claim`, or `slophound plan unblock`.
