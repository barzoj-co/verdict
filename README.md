# verdict

Open-core, multi-tenant, API-first Headless Test Management System (Go, PostgreSQL 16, MCP).

Licensed under [AGPL-3.0](LICENSE).

## Quick start (self-hosted)

```bash
docker compose up --build
curl -sS localhost:8080/healthz
curl -sS localhost:8080/readyz
```

Runtime requires `VERDICT_ADMIN_DATABASE_URL` and `VERDICT_APP_DATABASE_URL`. First boot needs a `CREATEROLE` or superuser admin URL so the process can create `verdict_migrator` and `verdict_app`. Later starts may use the migrator URL once those roles exist. The app URL must connect as `verdict_app`, not a superuser. See `.env.example`.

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
