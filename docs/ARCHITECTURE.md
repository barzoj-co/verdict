# Verdict Architecture (T-02)

This document describes only what is implemented in the current tree.

## Purpose

Verdict is an open-core, multi-tenant, API-first headless Test Management System. The tree covers T-00 bootstrap, T-01 multi-tenant domain schema (FORCE RLS, append-only grants, single/multi mode), and T-02 operator tenant provisioning, scoped bearer tokens, and append-only audit reads.

## Layout

| Path | Role |
|---|---|
| `api/common`, `api/public`, `api/operator` | TypeSpec contracts (source of truth for HTTP) |
| `gen/openapi`, `gen/go/*` | Generated OpenAPI 3.0 and Go stubs (`make generate`; gitignored) |
| `cmd/verdict` | Process entrypoint |
| `internal/server` | HTTP wiring over generated `strict-server` handlers |
| `internal/auth` | Bearer/operator auth middleware, scopes, token secrets |
| `internal/service` | Domain services (auth/tenant/token/audit) |
| `internal/store/postgres` | PostgreSQL driver, migrations, tenant context, auth helpers |
| `migrations/` | Embedded forward-only SQL migrations |
| `internal/apigen` | Bidirectional contract tests (OpenAPI ↔ mux) for public and operator |
| `internal/archtest` | Import boundary enforcement for DB drivers |
| `test/e2e` | Real Postgres + live HTTP E2E harness |
| `docs/` | Engineering standards and this architecture note |

## HTTP surfaces

Two separate TypeSpec `@service` packages emit two OpenAPI 3.0 documents and two Go packages:

- **Public** (`gen/openapi/verdict-public.yaml` → `gen/go/publicapi`):
  - `GET /healthz`, `GET /readyz` (unauthenticated)
  - `POST/GET /v1/tokens`, `DELETE /v1/tokens/{tokenId}` (bearer `vrd_…`, `admin` scope)
  - `GET /v1/audit-log` (bearer `vrd_…`, `admin` scope; read-only)
- **Operator** (`gen/openapi/verdict-operator.yaml` → `gen/go/operatorapi`):
  - `GET /admin/v1/healthz` (unauthenticated)
  - `POST/GET /admin/v1/tenants`, `GET /admin/v1/tenants/{tenantId}` (`VERDICT_OPERATOR_KEY` bearer)

Handlers are generated `strict-server` adapters on stdlib `net/http`. Public and operator muxes mount in one binary behind `internal/auth` middleware.

Auth rules:

- Public API uses bearer API tokens only in v1 (no OIDC).
- Operator key and public `vrd_` tokens are not interchangeable: each surface returns `401` for the other credential.
- Operator routes are absent from the public OpenAPI document by construction.
- Missing, malformed, unknown, expired, or revoked tokens return `401` with no tenant existence hint; revocation is immediate (no positive cache).

Scope matrix helpers live in `internal/auth` (`agent:ro` read-only, `agent:rw` catalog/run writes, `ci:ingest` ingest only, `admin` all tenant ops). `AllowedProject` enforces optional `project_ids` restrictions (callers map deny → `404`). A project-restricted admin token may mint only tokens whose `project_ids` are a non-empty subset of its own restriction. `project_ids: []` is rejected; omitted or null means unrestricted.

## Code generation pipeline

1. `tsp compile` for `api/public` and `api/operator` with `@typespec/openapi3` (`openapi-versions: ["3.0.0"]`, `warn-as-error: true`, `operation-id-strategy: explicit-only`, `omit-unreachable-types: true`).
2. `go tool oapi-codegen` with `models`, `client`, `std-http-server`, `strict-server`, `resolve-type-name-collisions: true`.
3. Zero OpenAPI post-processing or stripping scripts. `internal/apigen` asserts bidirectional OpenAPI ↔ mux coverage for both specs.

## Storage (PostgreSQL 16)

### Roles

1. **Admin** (`VERDICT_ADMIN_DATABASE_URL`, optional): `-bootstrap-roles` creates `verdict_migrator` / `verdict_app`, NOLOGIN helpers `verdict_auth` / `verdict_operator`, and installs `pg_trgm`.
2. **Migrator** (`VERDICT_MIGRATOR_DATABASE_URL`, required): applies embedded SQL migrations. Owns schema objects. No `TRUNCATE`. No `BYPASSRLS`.
3. **App** (`VERDICT_APP_DATABASE_URL`, required): runtime pool as `verdict_app`. Startup asserts non-superuser / no `BYPASSRLS`.
4. **Helpers** (`verdict_auth`, `verdict_operator`): NOLOGIN, no `BYPASSRLS`. Own narrowly-scoped `SECURITY DEFINER` functions (`SET search_path = pg_catalog, public`). Function ACLs revoke `PUBLIC EXECUTE` and grant `EXECUTE` only to `verdict_app` — never cross-tenant table `SELECT`. Helpers keep `USAGE` on `public` after bootstrap; `CREATE` is granted only until the auth-helper migration chain (`005`/`006`) finishes, then admin `EnsureHelperRoles` revokes it (migrator cannot revoke admin-granted schema privileges).

Token lookup before `app.tenant_id` is known uses `lookup_api_token_by_hash(p_token_hash)`. Lookup succeeds only for tokens whose tenant is `active` and not soft-deleted. Operator tenant create/list/get use `operator_create_tenant` / `operator_list_tenants` / `operator_get_tenant`. Creating a tenant whose slug already exists is a conflict unless that tenant has no tokens yet (single-mode bootstrap / recovery), in which case the operator call issues the initial admin token. That recovery path locks the tenant row so concurrent callers cannot mint more than one initial admin token. `last_used_at` updates run inside `WithTenant` after tenant resolution.

Lookup/storage errors during authentication return `503`; missing, malformed, unknown, expired, revoked, or inactive-tenant tokens return `401`.

### Deployment modes (`REQ-TEN-005`)

| Variable | Meaning |
|---|---|
| `VERDICT_MODE` | `multi` (default when empty) or `single` |
| `VERDICT_DEFAULT_TENANT_SLUG` | Required when `VERDICT_MODE=single` |
| `VERDICT_OPERATOR_KEY` | Required operator bearer secret (must not use `vrd_` prefix) |

`Store.WithTenant(ctx, tenantID, fn)` sets transaction-local `app.tenant_id`.

In `VERDICT_MODE=single`, startup trims `VERDICT_DEFAULT_TENANT_SLUG`, seeds the default tenant if needed, and, when that tenant has no tokens, issues an initial `admin` bearer secret and prints it once to the process log. Concurrent first starts serialize on the tenant row; only the winner receives the secret.

### Domain schema (auth-relevant)

- `tenants` — operator-managed registry
- `api_tokens` — `token_hash` (SHA-256 hex), `actor_type`, `scopes`, optional `project_ids`, soft-revoke via `revoked_at` / `revoked_by` (never physical delete)
- `audit_log` — append-only with `actor`, `actor_type`, `action`, `entity_type`, `entity_id`, `details`

Mutations `tenant.create`, `token.create`, and `token.revoke` write audit rows in the same database transaction.

### Enforcement

Every tenant-owned table keeps `ENABLE` + `FORCE ROW LEVEL SECURITY` and tenant isolation policies for `verdict_app`. Helper-role policies exist only to back the SECURITY DEFINER functions above. Runtime grants remain: mutable tables `SELECT/INSERT/UPDATE`; append-only tables `SELECT/INSERT`; zero `DELETE` / `TRUNCATE` for `verdict_app`.

`internal/archtest` confines `pgx` / `database/sql` to `internal/store/postgres` (and `test/`).

## Packaging

- Multi-stage `Dockerfile`: Node 22 emits OpenAPI, Go builds the binary, runtime is `distroless/static-debian12:nonroot`
- `compose.yml` runs the Go server with `postgres:16-alpine`, `-bootstrap-roles`, and `VERDICT_OPERATOR_KEY`

## CI baseline

GitHub Actions workflows pin third-party actions to full 40-character commit SHAs, declare least-privilege `permissions`, and run generate-drift checks, `go vet`, race tests with coverage gate (≥ 70%), golangci-lint, govulncheck, gosec, CodeQL (`go` + `actions`), dependency review, Postgres 16 E2E, and `scripts/no-leak.sh`.
