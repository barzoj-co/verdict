# verdict

Open-core, multi-tenant, API-first Headless Test Management System (Go, PostgreSQL 16, MCP).

Licensed under [AGPL-3.0](LICENSE).

## Quick start (self-hosted)

```bash
docker compose up --build
curl -sS localhost:8080/healthz
curl -sS localhost:8080/readyz
```

Runtime requires `VERDICT_APP_DATABASE_URL` and `VERDICT_MIGRATOR_DATABASE_URL`. Local compose passes `-bootstrap-roles` with `VERDICT_ADMIN_DATABASE_URL` (CREATEROLE/superuser) so first boot can create `verdict_migrator` / `verdict_app` and install required extensions (`pg_trgm`). Passwords are set only when those roles are created. The app URL must connect as `verdict_app` (non-superuser, no `BYPASSRLS`). See `.env.example`.

## Develop

```bash
make generate   # TypeSpec → OpenAPI 3.0 → oapi-codegen (writes gen/)
make test       # unit + contract + archtest
make test-e2e   # real Postgres E2E (requires DB URLs; see .env.example)
make check      # generate + vet + test + lint
```

See [`AGENTS.md`](AGENTS.md), [`docs/ENGINEERING_STANDARDS.md`](docs/ENGINEERING_STANDARDS.md), and [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md).

## Privacy hygiene

This public repository must not contain personal names, private infra details, hosting providers, production domains/IPs, or secrets. Use neutral roles (`maintainer`, `operator`, `developer`). Cases and results must not contain PHI; token secrets are never logged.
