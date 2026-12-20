---
name: go-clean-slice
description: Use when adding, fixing, debugging, or refactoring Go packages, CLI commands, HTTP handlers, SQL queries, or table-driven tests.
---

# Go Clean Slice Playbook

Load this skill when modifying `.go` packages, CLI commands, HTTP handlers, or database code.

## 1. Idiomatic Go & Error Handling
- Return explicit errors wrapped with `%w` (`fmt.Errorf("load config %s: %w", path, err)`)—never discard errors silently or panic in non-`main`/`cmd` production packages (`GO-PROD-PANIC`).
- Keep `internal/` packages cohesive and stdlib-first; avoid `utils`/`common`/`helpers` grab-bags.
- Never silence linters with bare `//nolint` (`SLOP-SILENCE`); always include the specific linter and `// <reason>` when justified.

## 2. Context, Networking & SQL Safety
- Accept `ctx context.Context` as the first parameter on I/O, RPC, and DB functions; never leave `context.TODO()` in production paths (`GO-TODO-CONTEXT`).
- Never use `http.DefaultClient` (`GO-DEFAULT-HTTP`); construct `&http.Client{Timeout: ...}` with explicit timeouts and bounded response reads (`io.LimitReader`).
- Never build SQL with `fmt.Sprintf` (`GO-SQL-SPRINTF`) or string concatenation; always pass query parameters (`$1`, `?`).
- Validate and confine file/process inputs; use `exec.CommandContext(ctx, bin, args...)` with `--` option terminators—never invoke `sh -c` on dynamic strings.

## 3. Concurrency & Table-Driven Tests
- Keep goroutine lifetimes bounded (contexts, waitgroups, closed channels); avoid shared mutable globals.
- Write table-driven tests (`t.Run`, `t.TempDir()`) in the owning `*_test.go` file covering edge inputs, error paths, and concurrency races (`go vet ./...`, `go test -race -count=1 ./...`); update or delete superseded tests instead of spawning per-PR regression files, and never leave bare `t.Skip` or empty tests (`SLOP-TEST-SKIP`, `SLOP-TEST-EMPTY`).
- Ensure every file uses LF line endings and zero placeholder `TODO` markers or `fmt.Println` debug prints (`SLOP-DEBUG`).
