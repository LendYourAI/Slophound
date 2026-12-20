---
name: ts-clean-slice
description: Use when adding, fixing, debugging, or refactoring TypeScript or JavaScript modules, runtime validators, async handlers, or tests.
---

# TypeScript / JavaScript Clean Slice Playbook

Load this skill when editing `.ts`, `.tsx`, `.js`, `.jsx`, or test suites in a TypeScript/JavaScript repository.

## 1. Type Safety & Zero Silencing
- Enable `"strict": true`, `"noImplicitAny": true`, and `"strictNullChecks": true` in `tsconfig.json`. Never weaken compiler flags to pass a build.
- Replace `any` (`TS-ANY`) with narrow interfaces, generics, or `unknown` narrowed by explicit type guards or schema validators.
- Model finite states with **discriminated unions** and exhaustiveness checks (`never`) instead of optional-property bags.
- Never suppress errors with `@ts-ignore`, `@ts-nocheck`, or bare `eslint-disable` (`SLOP-SILENCE`). When `@ts-expect-error` is unavoidable in tests, include `-- <reason>`.

## 2. Security & Runtime Boundaries
- Validate untrusted HTTP, webhook, env, and JSON payloads at module entry points using explicit runtime schemas (such as Zod or strict parsers).
- Never use `eval()`, `new Function()`, or string-timer code (`TS-EVAL`).
- Never assign raw strings to `dangerouslySetInnerHTML`, `innerHTML`, `outerHTML`, or `insertAdjacentHTML` without an explicit sanitizer (`TS-DANGEROUS-HTML`).
- Never expose server credentials inside client env prefixes (`NEXT_PUBLIC_*`, `VITE_*`, `REACT_APP_*`; `TS-PUBLIC-SECRET`).
- Pin dependencies cleanly—never write `"*"` or `"latest"` in `package.json` (`TS-UNPINNED-DEP`).

## 3. Clean Control Flow & Deterministic Tests
- Keep functions small and early-return oriented. Never write empty `catch {}` blocks (`SLOP-SWALLOW`); either handle, wrap with context, or rethrow.
- Remove `console.log` / `debugger` statements (`SLOP-DEBUG`) and placeholder stubs (`SLOP-STUB`) before staging.
- Never disable or leave empty tests (`.skip`, `.only`, empty test bodies; `SLOP-TEST-SKIP`, `SLOP-TEST-EMPTY`). Extend the owning module's existing test file instead of spawning one-off `*-regressions.test.*` files, update or delete superseded tests when behavior changes, and verify both error paths and happy paths in `vitest` / `node --test` / `tsc --noEmit`.
