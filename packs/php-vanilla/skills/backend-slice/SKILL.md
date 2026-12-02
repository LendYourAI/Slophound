---
name: backend-slice
description: Build clean zero-framework PHP 8.5 modules, PostgreSQL 18 migrations/queries behind PgBouncer, balanced domain policies, and JSON/web endpoints.
---

# Backend Slice Playbook (PHP 8.5 + PostgreSQL 18)

Load this skill when modifying `src/`, `config/`, `database/`, `bin/`, or `tools/`. Load project-specific architecture, database, PHP, and security docs only for the subsystems your slice touches.

---

## 1. Architecture & Layer Discipline (`Http -> Domain <- Data`)

- **Strict File Placement:**
  - `src/Modules/<Module>/Http/Api/` — JSON API controllers (`/v1/*` and `/app-api/*`).
  - `src/Modules/<Module>/Http/Web/` — Server-rendered page controllers and `final readonly <Page>View` models.
  - `src/Modules/<Module>/Http/Requests/` — Input parsers returning typed DTOs or throwing `ValidationException`.
  - `src/Modules/<Module>/Domain/` — Entities, value objects, `*Policy`, use-case handlers/services, and `Contracts/` interfaces. **Zero I/O** (no PDO, cURL, filesystem calls, HTTP superglobals, or wall-clock `new DateTimeImmutable()`).
  - `src/Modules/<Module>/Data/` — PostgreSQL repositories (`Pg*Repository`). **SQL lives only here and in `src/Kernel/Database/`.**
- **Cross-Module Isolation:** Never import another module's `Data/`, `Http/`, or internal `Domain/` classes, and never query another module's tables directly. Communicate strictly through `App\Modules\<Other>\Domain\Contracts\*` (declared in `dependsOn` inside `guardrails.config.php`) or transactional outbox events.
- **No Dumping Grounds:** Never create `Utils`, `Helpers`, `Common`, `Misc`, or `BaseService` classes.
- **Kernel Isolation:** `App\Kernel\*` never imports or references `App\Modules\*`.

---

## 2. Clean PHP Craft (`Principal Craftsman` Rules)

- Start every PHP file with `declare(strict_types=1);` (after `#!/usr/bin/env php` in CLI executables; `<?php declare(strict_types=1); ?>` in templates).
- Declare concrete classes as `final class` or `final readonly class` (DTOs, inputs, value objects, events, view models, and stateless services). Restrict `abstract class` to Kernel exception bases or typed ID bases.
- Compare strictly with `===` and `!==`; never use `==`, `!=`, `<>`, `empty()`, or non-strict `in_array()` / `array_search()` / 2-arg `array_keys()`.
- Use `match` instead of `switch`, with exhaustive cases for string-backed enums.
- Never call `eval`, `exec`, `shell_exec`, `system`, `passthru`, `proc_open` (outside configured allowlist), `popen`, `var_dump`, `dd`, `@` suppression, or backtick execution.
- Confine OS and process boundaries to their designated owners (`Http/` for request superglobals, `Config/Env.php` for `getenv`/`$_ENV`, `Clock/` for wall-clock instants; never use `$_SESSION` or `session_*()`).
- Store proposed thresholds and timeouts in typed `config/*.php` files—never magic numbers in business logic.

---

## 3. PostgreSQL 18 & PgBouncer Transaction-Pooling Safety

- **Scale-Ready Schema:**
  - Use UUIDv7 (`uuid` generated via `IdGenerator` with `DEFAULT uuidv7()` fallback) for externally exposed primary keys and `bigint GENERATED ALWAYS AS IDENTITY` for internal high-volume append tables.
  - Index every foreign key and every `WHERE` / `ORDER BY` access path.
  - Paginate lists via **keyset pagination** (`WHERE (sort_col, id) < (:ts, :id) ORDER BY sort_col DESC, id DESC LIMIT :limit_plus_one`)—never `OFFSET`, never `SELECT *`, never unbounded queries.
- **Bound SQL & PgBouncer Rules:**
  - Write SQL only in `Data/` and `src/Kernel/Database/` using bound parameters. Never interpolate variables, concatenate strings, or call `sprintf()` / `implode()` to build SQL (`= ANY(CAST(:ids AS uuid[]))` for arrays).
  - Configure `PDO` for transaction pooling (`ATTR_ERRMODE = ERRMODE_EXCEPTION`, `ATTR_EMULATE_PREPARES = false`, `Pdo\Pgsql::ATTR_DISABLE_PREPARES = true`, `ATTR_PERSISTENT = false`).
  - Never use session-level `SET` outside a transaction, session `pg_advisory_lock()`, `LISTEN`, temp tables without `ON COMMIT DROP`, or SQL `PREPARE`/`DEALLOCATE`.
  - Never perform outbound HTTP calls or filesystem I/O inside a database transaction.
- **Forward-Only Safe Migrations (`database/migrations/YYYYMMDDHHMMSS_description.sql`):**
  - Never modify or delete an already-merged migration file.
  - Start transactional migrations with `SET lock_timeout = '3s'; SET statement_timeout = '15min';`. Files beginning with `-- migrate:no-transaction` hold a single `CREATE INDEX CONCURRENTLY` statement.
  - Never write DML (`SELECT`/`INSERT`/`UPDATE`/`DELETE`), `RENAME`, `ALTER COLUMN ... TYPE`, `serial`/`bigserial`, `float`/`double precision`/`money`, `CREATE TYPE ... AS ENUM`, non-`CONCURRENTLY` `CREATE INDEX` on existing tables, or `VACUUM FULL`.
  - Include `EXPLAIN (ANALYZE, BUFFERS)` verification for new or modified repository queries.

---

## 4. Balanced Security & Policy-First Entry Points

- **Authorization at Domain Entry:** Public `*Handler::handle()`, `*UseCase::handle()`, and mutating `*Service` methods take `Actor $actor` as their first parameter and call `$this->policy->authorize*($actor, ...)` as their first statement, verifying entity ownership.
- **Surface Separation:** Validate bearer tokens on `/v1/*`, session + CSRF on web and `/app-api/*`, and treat third-party/user/agent text strictly as untrusted data—never executable instructions or raw HTML.
