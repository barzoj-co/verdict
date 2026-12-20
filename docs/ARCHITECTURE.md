# Verdict Architecture (T-00)

This document describes only what is implemented in the current tree.

## Purpose

Verdict is an open-core, multi-tenant, API-first headless Test Management System. T-00 establishes the repository skeleton: contract-first HTTP surfaces, PostgreSQL 16 storage harness with RLS and append-only permissions, a minimal self-hosted binary, and the CI/security baseline.

## Layout

| Path | Role |
|---|---|
| `api/common`, `api/public`, `api/operator` | TypeSpec contracts (source of truth for HTTP) |
| `gen/openapi`, `gen/go/*` | Generated OpenAPI 3.0 and Go stubs (`make generate`; gitignored) |
| `cmd/verdict` | Process entrypoint |
| `internal/server` | HTTP wiring over generated `strict-server` handlers |
| `internal/store/postgres` | PostgreSQL driver, migrations, tenant context helpers |
| `migrations/` | Embedded SQL migrations |
| `internal/apigen` | Bidirectional contract tests (OpenAPI ↔ mux) for public and operator |
| `internal/archtest` | Import boundary enforcement for DB drivers |
| `test/e2e` | Real Postgres + live HTTP E2E harness |
| `docs/` | Engineering standards and this architecture note |

## HTTP surfaces

Two separate TypeSpec `@service` packages emit two OpenAPI 3.0 documents and two Go packages:

- **Public** (`gen/openapi/verdict-public.yaml` → `gen/go/publicapi`): `GET /healthz`, `GET /readyz`
- **Operator** (`gen/openapi/verdict-operator.yaml` → `gen/go/operatorapi`): `GET /admin/v1/healthz`

Handlers are generated `strict-server` adapters on stdlib `net/http`. No web framework. Public and operator muxes are mounted in one binary.

`GET /healthz` and `GET /admin/v1/healthz` are liveness checks (process up). `GET /readyz` checks PostgreSQL connectivity and returns 503 when the database is unreachable. Health/readiness expose no tenant data and require no auth in T-00.

Shared error shape (`ProblemDetails`) and cursor pagination primitives live in `api/common` for later endpoints.

## Code generation pipeline

1. `tsp compile` for `api/public` and `api/operator` with `@typespec/openapi3` (`openapi-versions: ["3.0.0"]`, `warn-as-error: true`, `operation-id-strategy: explicit-only`, `omit-unreachable-types: true`).
2. `go tool oapi-codegen` with `models`, `client`, `std-http-server`, `strict-server`, `resolve-type-name-collisions: true`.
3. Zero OpenAPI post-processing or stripping scripts. Operator routes are absent from the public document by construction (separate packages); `internal/apigen` asserts that.

## Storage (PostgreSQL 16)

Role separation (admin → migrator → app):

1. **Admin** (`VERDICT_ADMIN_DATABASE_URL`, optional): used only with `-bootstrap-roles` to create `verdict_migrator` and `verdict_app`. Requires a `CREATEROLE` or superuser connection. Passwords are set only at `CREATE ROLE` time and are never rewritten on later boots.
2. **Migrator** (`VERDICT_MIGRATOR_DATABASE_URL`, required): applies embedded SQL migrations (`//go:embed` under `migrations/`).
3. **App** (`VERDICT_APP_DATABASE_URL`, required): runtime pool as `verdict_app`. Startup asserts `current_user = verdict_app` and rejects `rolsuper` / `rolbypassrls`.

`EnsureRoles` and `Migrate` run under a PostgreSQL advisory lock so concurrent process starts do not race.

Bootstrap schema:

- `tenants` — tenant registry
- `audit_log` — append-only audit trail

Enforcement:

- `ENABLE ROW LEVEL SECURITY` + `FORCE ROW LEVEL SECURITY` on tenant-owned tables
- Policies key off `current_setting('app.tenant_id', true)::uuid`
- `verdict_app` has no `DELETE` on domain/audit tables and no `UPDATE`/`DELETE` on `audit_log`
- Schema changes run under a separate migration role; the app role cannot escalate

`internal/archtest` fails CI if `github.com/jackc/pgx/...` or `database/sql` are imported outside `internal/store/postgres` (and the `test/` harness).

## Packaging

- Multi-stage `Dockerfile`: Node 22 emits OpenAPI, Go builds the binary, runtime is `distroless/static-debian12:nonroot`
- `compose.yml` runs the Go server with `postgres:16-alpine` and `-bootstrap-roles` for one-command local startup

## CI baseline

GitHub Actions workflows pin third-party actions to full 40-character commit SHAs, declare least-privilege `permissions`, and run generate-drift checks, `go vet`, race tests with coverage gate (≥ 70%), golangci-lint, govulncheck, gosec, CodeQL (`go` + `actions`), dependency review, Postgres 16 E2E, and `scripts/no-leak.sh`.
