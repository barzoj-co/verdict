# verdict

Open-core, multi-tenant, API-first Headless Test Management System (Go, PostgreSQL 16, MCP).

Licensed under [AGPL-3.0](LICENSE).

## Quick start (self-hosted)

```bash
docker compose up --build
curl -sS localhost:8080/healthz
curl -sS localhost:8080/readyz
```

Runtime requires `VERDICT_APP_DATABASE_URL` and `VERDICT_MIGRATOR_DATABASE_URL`. Local compose passes `-bootstrap-roles` (args only; image `ENTRYPOINT` is `/verdict`) with `VERDICT_ADMIN_DATABASE_URL`. That admin connection must be a **superuser**, or the **database and `public` schema owner with `CREATEROLE`**, so first boot can create `verdict_migrator` / `verdict_app`, grant `CONNECT`/schema privileges, and install `pg_trgm`. `CREATEROLE` alone is not enough. Passwords are set only when those roles are created. The app URL must authenticate as `verdict_app` for both `session_user` and `current_user` (non-superuser, no `BYPASSRLS`). See `.env.example` and [`deploy/README.md`](deploy/README.md) for the production template.

## Develop

```bash
make generate   # TypeSpec → OpenAPI 3.0 → oapi-codegen (writes gen/)
make test       # unit + contract + archtest
make test-e2e   # real Postgres E2E (requires DB URLs; see .env.example)
make check      # generate + fmtcheck + vet + test + lint
```

See [`AGENTS.md`](AGENTS.md), [`docs/ENGINEERING_STANDARDS.md`](docs/ENGINEERING_STANDARDS.md), and [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md).

## Dogfooding CI ingest (optional)

The `postgres e2e` GitHub Actions job can ingest E2E JUnit into a live Verdict instance and post a non-blocking PR summary comment when these repository secrets are set (forks without secrets skip cleanly):

| Secret / var | Purpose |
|---|---|
| `VERDICT_API_URL` | Base URL of the Verdict API (never logged) |
| `VERDICT_CI_TOKEN` | Bearer token with `ci:ingest` |
| `VERDICT_PROJECT_ID` | Gate that dogfooding is configured (UUID; not printed) |
| `vars.VERDICT_PROJECT_KEY` | Project key for ingest (default `TMS`) |

Flow: `go test -json` → `cmd/junitconv` → `scripts/ci-ingest-junit.sh` → `cmd/cisummary` → idempotent PR comment (`<!-- verdict-ci-summary -->`). Ingest and comment steps use `continue-on-error: true` so they never mask the E2E exit code. No production hosts or tokens belong in this repository.

## Privacy hygiene

This public repository must not contain personal names, private infra details, hosting providers, production domains/IPs, or secrets. Use neutral roles (`maintainer`, `operator`, `developer`). Cases and results must not contain PHI; token secrets are never logged.
