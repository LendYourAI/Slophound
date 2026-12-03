---
name: backend-slice
description: Use when adding, fixing, debugging, or refactoring zero-framework PHP 8.5 modules, PostgreSQL migrations, domain policies, or API endpoints.
---

# Backend Slice Playbook (PHP 8.5 + PostgreSQL 18)

Load when modifying `src/`, `config/`, `database/`, `bin/`, or `tools/`.

## 1. Architecture (`Http -> Domain <- Data`)
- `Http/Api/` & `Http/Web/`: Request controllers, `ValidationException` parsers, `final readonly <Page>View` models.
- `Domain/`: Entities, value objects, `*Policy`, handlers, and `Contracts/`. **Zero I/O** (no PDO, cURL, filesystem, superglobals, or `new DateTimeImmutable()`).
- `Data/`: `Pg*Repository` implementations. SQL belongs strictly here and in `src/Kernel/Database/`.
- Cross-module calls use `App\Modules\<Other>\Domain\Contracts\*` (`dependsOn`) or outbox events. `Kernel` never imports `Modules`; never create `Utils`/`Helpers`/`Common`.

## 2. Clean PHP 8.5 Craft
- Every file starts with `declare(strict_types=1);`. Concrete classes are `final class` or `final readonly class`.
- Strict comparisons (`===`, `!==`, strict `in_array`/`array_search`) and exhaustive `match` on backed enums; no `empty()` or `switch`.
- Ban `eval`, `exec`, `shell_exec`, `system`, `passthru`, `proc_open`, `popen`, `var_dump`, `dd`, `@`, `session_*`, and magic business constants outside `config/*.php`.

## 3. PostgreSQL 18, PgBouncer & Migrations
- Use UUIDv7 for public PKs and `bigint GENERATED ALWAYS AS IDENTITY` for append logs; index all FKs and `WHERE`/`ORDER BY` columns; use **keyset pagination** (never `OFFSET` or `SELECT *`).
- Bind all SQL parameters (`= ANY(CAST(:ids AS uuid[]))`); configure PDO with `ATTR_EMULATE_PREPARES = false`, `Pdo\Pgsql::ATTR_DISABLE_PREPARES = true`, `ATTR_PERSISTENT = false`. No session `SET`, advisory locks, `LISTEN`, or I/O inside transactions.
- **Forward-only migrations (`database/migrations/`):** Never edit/delete merged files. Start with `SET lock_timeout = '3s'; SET statement_timeout = '15min';` (or `-- migrate:no-transaction` for `CREATE INDEX CONCURRENTLY`). Verify queries with `EXPLAIN (ANALYZE, BUFFERS)`.

## 4. Balanced Security
- Entry points (`handle()`) accept `Actor $actor` first and enforce `$this->policy->authorize*($actor, ...)` before mutation.
- Bearer auth on `/v1/*`; session + CSRF on web and `/app-api/*`; treat external/agent text strictly as untrusted data.
