# Verdict Architecture (T-01)

This document describes only what is implemented in the current tree.

## Purpose

Verdict is an open-core, multi-tenant, API-first headless Test Management System. The tree currently covers the T-00 bootstrap plus T-01 multi-tenant domain schema: PostgreSQL 16 tables with composite tenant FKs, FORCE RLS, append-only runtime grants, and single/multi deployment mode via environment configuration.

## Layout

| Path | Role |
|---|---|
| `api/common`, `api/public`, `api/operator` | TypeSpec contracts (source of truth for HTTP) |
| `gen/openapi`, `gen/go/*` | Generated OpenAPI 3.0 and Go stubs (`make generate`; gitignored) |
| `cmd/verdict` | Process entrypoint |
| `internal/server` | HTTP wiring over generated `strict-server` handlers |
| `internal/store/postgres` | PostgreSQL driver, migrations, tenant context, deployment mode |
| `migrations/` | Embedded forward-only SQL migrations |
| `internal/apigen` | Bidirectional contract tests (OpenAPI ↔ mux) for public and operator |
| `internal/archtest` | Import boundary enforcement for DB drivers |
| `test/e2e` | Real Postgres + live HTTP E2E harness (RLS, append-only, modes) |
| `docs/` | Engineering standards and this architecture note |

## HTTP surfaces

Two separate TypeSpec `@service` packages emit two OpenAPI 3.0 documents and two Go packages:

- **Public** (`gen/openapi/verdict-public.yaml` → `gen/go/publicapi`): `GET /healthz`, `GET /readyz`
- **Operator** (`gen/openapi/verdict-operator.yaml` → `gen/go/operatorapi`): `GET /admin/v1/healthz`

Handlers are generated `strict-server` adapters on stdlib `net/http`. No web framework. Public and operator muxes are mounted in one binary.

`GET /healthz` and `GET /admin/v1/healthz` are liveness checks (process up). `GET /readyz` checks PostgreSQL connectivity and returns 503 when the database is unreachable. Health/readiness expose no tenant data and require no auth yet.

Shared error shape (`ProblemDetails`) and cursor pagination primitives live in `api/common` for later endpoints.

## Code generation pipeline

1. `tsp compile` for `api/public` and `api/operator` with `@typespec/openapi3` (`openapi-versions: ["3.0.0"]`, `warn-as-error: true`, `operation-id-strategy: explicit-only`, `omit-unreachable-types: true`).
2. `go tool oapi-codegen` with `models`, `client`, `std-http-server`, `strict-server`, `resolve-type-name-collisions: true`.
3. Zero OpenAPI post-processing or stripping scripts. Operator routes are absent from the public document by construction (separate packages); `internal/apigen` asserts that.

## Storage (PostgreSQL 16)

### Roles

1. **Admin** (`VERDICT_ADMIN_DATABASE_URL`, optional): used with `-bootstrap-roles` to create `verdict_migrator` / `verdict_app` and install required extensions (`pg_trgm`). Role creation needs `CREATEROLE` or superuser; installing `pg_trgm` needs `CREATE` on the database (typically superuser or database owner). Passwords are set only at `CREATE ROLE` time. Migrations never run `CREATE EXTENSION` as `verdict_migrator`.
2. **Migrator** (`VERDICT_MIGRATOR_DATABASE_URL`, required): applies embedded SQL migrations (`//go:embed` under `migrations/`). Owns schema objects. Has `SELECT/INSERT/UPDATE/DELETE` for migrations; never `TRUNCATE`. Forward migrations that backfill under `FORCE ROW LEVEL SECURITY` temporarily disable RLS as table owner, then restore `ENABLE` + `FORCE`.
3. **App** (`VERDICT_APP_DATABASE_URL`, required): runtime pool as `verdict_app`. Startup asserts `current_user = verdict_app` and rejects `rolsuper` / `rolbypassrls`.

`EnsureRoles` / `EnsureExtensions` and `Migrate` run under a PostgreSQL advisory lock so concurrent process starts do not race. Before migrate, Open checks that `pg_trgm` is installed and returns an actionable error if bootstrap was skipped.

### Deployment modes (`REQ-TEN-005`)

Same binary, configured only via environment:

| Variable | Meaning |
|---|---|
| `VERDICT_MODE` | `multi` (default when empty) or `single`; other values are rejected |
| `VERDICT_DEFAULT_TENANT_SLUG` | Required when `VERDICT_MODE=single`; inserts a deterministic tenant id derived from the slug if missing (existing tenant state is preserved on restart) |

`Store.WithTenant(ctx, tenantID, fn)` opens a transaction and sets `set_config('app.tenant_id', tenantID.String(), true)` (transaction-local) before running `fn`.

### Domain schema

Operator-managed:

- `tenants` — `id`, `slug` (partial unique when not deleted), `name`, `status`, soft-delete columns

Tenant-owned (composite PK `(tenant_id, id)` unless noted):

- `api_tokens` — hashed bearer tokens and scopes
- `projects` — per-tenant project keys (partial unique `(tenant_id, key)`); holds `suite_seq` / `case_seq`
- `test_suites` — nestable tree via `parent_id`; codes like `TS-<KEY>-<n>`; composite FKs to projects and parent suites
- `test_cases` — codes like `TC-<KEY>-<n>`; `steps` JSONB; generated `search_tsv`; GIN + `pg_trgm` indexes; **no** `requirement_refs` column (requirements link only via `issue_links`)
- `test_case_revisions` — **append-only** JSON snapshots per revision
- `issue_links` — tracker-agnostic links (`jira`, `github`, `bitbucket`, `asana`, `linear`, `custom`)
- `test_runs` — manual/ci/mixed runs with environment JSON
- `test_run_expected_cases` — **append-only** frozen subtree snapshot; PK `(tenant_id, run_id, test_case_id)`
- `ci_ingests` — **append-only** junit/robot ingest records
- `test_results` — **append-only** results (superseded rows remain as history)
- `unmapped_results` — CI rows awaiting mapping
- `audit_log` — **append-only** (`actor`, `action`, `entity_type`, `entity_id`, `details`)

### Enforcement

On every tenant-owned table listed above:

- `ENABLE ROW LEVEL SECURITY` + `FORCE ROW LEVEL SECURITY`
- Policy for `verdict_app`: `USING` / `WITH CHECK` on `tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid`
- Composite foreign keys always include `tenant_id` so cross-tenant references fail at the database

`verdict_app` privileges:

- Mutable tables (`tenants`, `api_tokens`, `projects`, `test_suites`, `test_cases`, `issue_links`, `test_runs`, `unmapped_results`): `SELECT, INSERT, UPDATE` only
- Append-only tables (`audit_log`, `test_case_revisions`, `test_run_expected_cases`, `ci_ingests`, `test_results`): `SELECT, INSERT` only
- Zero `DELETE` and zero `TRUNCATE` on any table; the runtime role cannot `GRANT` itself privileges

`internal/archtest` fails CI if `github.com/jackc/pgx/...` or `database/sql` are imported outside `internal/store/postgres` (and the `test/` harness).

## Packaging

- Multi-stage `Dockerfile`: Node 22 emits OpenAPI, Go builds the binary, runtime is `distroless/static-debian12:nonroot`
- `compose.yml` runs the Go server with `postgres:16-alpine` and `-bootstrap-roles` (roles + `pg_trgm`) for one-command local startup

## CI baseline

GitHub Actions workflows pin third-party actions to full 40-character commit SHAs, declare least-privilege `permissions`, and run generate-drift checks, `go vet`, race tests with coverage gate (≥ 70%), golangci-lint, govulncheck, gosec, CodeQL (`go` + `actions`), dependency review, Postgres 16 E2E, and `scripts/no-leak.sh`.
