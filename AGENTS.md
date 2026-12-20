# Agent guide — Verdict

## Must-read

- Engineering rules: [`docs/ENGINEERING_STANDARDS.md`](docs/ENGINEERING_STANDARDS.md)
- Current design only: [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md)

## Day-to-day commands

| Command | Purpose |
|---|---|
| `make generate` | Compile TypeSpec → OpenAPI 3.0 → `oapi-codegen` into `gen/` |
| `make test` | Unit/arch/contract tests (runs `generate` first) |
| `make test-e2e` | Real Postgres + live HTTP E2E |
| `go run ./cmd/junitconv` | Convert `go test -json` → JUnit XML for CI ingest |
| `go run ./cmd/cisummary` | Format Verdict CI PR summary markdown from ingest JSON + JUnit |
| `make lint` | golangci-lint |
| `make check` | generate + vet + test + lint |
| `go test ./internal/archtest/...` | DB driver import boundary (`archtest`) |

`gen/` is gitignored. Never hand-edit generated OpenAPI or Go stubs; change TypeSpec and regenerate.

## Hygiene (mandatory)

- Neutral roles only in code, docs, comments, commits, and PRs: `maintainer`, `operator`, `developer`.
- No personal names, private infra repos, hosting providers, production domains/IPs, or secrets in this repository.
- Public (`/v1/*`) and operator (`/admin/v1/*`) contracts stay in separate TypeSpec packages — no OpenAPI splice/strip scripts.
- Storage drivers (`pgx`, `database/sql`) stay inside `internal/store/postgres` (plus `test/` harness when needed).
- Update `docs/ARCHITECTURE.md` in the same PR as structural changes; describe only what is implemented.
