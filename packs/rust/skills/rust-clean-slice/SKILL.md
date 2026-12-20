---
name: rust-clean-slice
description: Use when adding, fixing, debugging, or refactoring Rust crates, typed error enums, unsafe blocks, Clippy fixes, or Cargo tests.
---

# Rust Clean Slice Playbook

Load this skill when editing Rust crates (`Cargo.toml`, `src/**/*.rs`, `tests/**/*.rs`).

## 1. Error Propagation & Zero Shortcuts
- Propagate recoverable failures via `Result<T, E>` and the `?` operator using typed domain error enums (`thiserror` or clean std `Display`/`Error` impls).
- Never call `.unwrap()` in non-test production `src/` files (`RS-UNWRAP`); use `?`, `.ok_or_else(...)`, or explicit invariant checks with contextual error messages.
- Remove `todo!()`, `unimplemented!()`, and `dbg!()` before committing (`RS-PLACEHOLDER`).
- Never silence warnings with bare `#[allow(warnings)]` (`SLOP-SILENCE`); target narrow lints with inline `// <reason>` only when strictly required.

## 2. Explicit `unsafe` Safety Contracts
- Avoid `unsafe` whenever safe abstractions suffice.
- Every `unsafe { ... }` block or `unsafe fn` **must** carry an immediately preceding or inline `// SAFETY:` comment explaining every upheld precondition (`RS-UNSAFE-SAFETY`)—aliasing, alignment, bounds, lifetime, and thread-safety guarantees.

## 3. Scope, Clippy & Testing
- Keep lifetime annotations (`'a`, `'static`) minimal and idiomatic; prefer borrowing slices (`&[T]`, `&str`) over unnecessary `.clone()` allocations.
- Keep unit tests inside `#[cfg(test)] mod tests { ... }` or owning `tests/` modules without bare `#[ignore]` or empty tests (`SLOP-TEST-SKIP`, `SLOP-TEST-EMPTY`); extend existing suites and remove superseded tests instead of spawning per-PR regression files.
- Verify every slice with `cargo clippy --all-targets -- -D warnings` and `cargo test`.
