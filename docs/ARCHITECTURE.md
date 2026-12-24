# Verdict Architecture (T-10)

This document describes only what is implemented in the current tree.

## Purpose

Verdict is an open-core, multi-tenant, API-first headless Test Management System. The tree covers T-00 bootstrap, T-01 multi-tenant domain schema (FORCE RLS, append-only grants, single/multi mode), T-02 operator tenant provisioning / scoped bearer tokens / append-only audit reads, T-03 catalog CRUD for projects, nestable test suites, and test cases (including soft deletes, append-only revisions, and optimistic concurrency), T-04 tracker-agnostic external issue links with optional provider adapters and cross-project coverage, T-05 full-text / trigram / faceted search over live catalog data, T-06 unified test runs with frozen expected-case snapshots and append-only result revisions, T-07 bulk CI ingest (JUnit XML / Robot Framework `output.xml`) with append-only unmapped results, T-08 visibility (run not-run list, per-case history, failing/flaky analytics) plus ops baselines (indexes, backup/restore verification), T-09 Streamable HTTP MCP at `/mcp` over the shared domain service, and T-10 dogfooding cutover (catalog `automation_key` CI gate, JUnit ingest, non-blocking PR summary).

## Layout

| Path | Role |
|---|---|
| `api/common`, `api/public`, `api/operator` | TypeSpec contracts (source of truth for HTTP) |
| `gen/openapi`, `gen/go/*` | Generated OpenAPI 3.0 and Go stubs (`make generate`; gitignored) |
| `cmd/verdict` | Process entrypoint |
| `cmd/junitconv` | Converts `go test -json` → JUnit XML for CI ingest (`key_rule=name`) |
| `cmd/cisummary` | Formats a URL-free Verdict CI PR summary markdown from ingest JSON + JUnit |
| `internal/junitconv` | JUnit conversion + `automation_key` mapping for CI ingest |
| `internal/cisummary` | Parse/format helpers for the non-blocking PR summary comment |
| `internal/tmscatalog` | Embedded active dogfooding catalog (`TC-TMS-1..70`, `TC-TMS-83..98` → `automation_key`) + E2E declare audit |
| `internal/server` | HTTP wiring over generated `strict-server` handlers + MCP mount; centralized `MapError` → RFC 9457 `ProblemDetails` |
| `internal/transport/mcp` | Streamable HTTP MCP tools (official Go SDK); decode → `internal/service` → encode |
| `internal/apiencode` | Shared REST/MCP response mapping from `internal/service` domain types to public API shapes |
| `internal/auth` | Bearer/operator auth middleware, scopes, token secrets |
| `internal/service` | Domain services (auth/tenant/token/audit + catalog + issue links + search + runs + ingest); re-exports store row/query types for transport |
| `internal/ingest` | JUnit / Robot Framework XML parsers (no DB imports); XXE rejection and duplicate collapse |
| `internal/issueprovider` | Optional read-only tracker adapter interface and registry |
| `internal/store/postgres` | PostgreSQL driver, migrations, tenant context; auth + catalog (projects/suites/cases) + issue-link + search + run + ingest helpers; shared `insertAudit` |
| `migrations/` | Embedded forward-only SQL migrations |
| `internal/apigen` | Bidirectional contract tests (OpenAPI ↔ mux) plus OpenAPI/generated-stub fidelity checks for public and operator |
| `internal/archtest` | Import boundary enforcement: DB drivers confined to `internal/store/postgres`; HTTP/MCP transport, `apiencode`, and `auth` must not import the postgres store |
| `test/e2e` | Real Postgres + live HTTP/MCP E2E harness |
| `docs/` | Engineering standards and this architecture note |

## HTTP surfaces

Two separate TypeSpec `@service` packages emit two OpenAPI 3.0 documents and two Go packages, plus an MCP Streamable HTTP endpoint outside OpenAPI:

- **Public** (`gen/openapi/verdict-public.yaml` → `gen/go/publicapi`):
  - `GET /healthz`, `GET /readyz` (unauthenticated)
  - `POST/GET /v1/tokens`, `DELETE /v1/tokens/{tokenId}` (bearer `vrd_…`, `admin` scope)
  - `GET /v1/audit-log` (bearer `vrd_…`, `admin` scope; read-only)
  - Projects: `POST/GET /v1/projects`, `GET/PATCH/DELETE /v1/projects/{projectKey}`
  - Suites: `POST/GET /v1/projects/{projectKey}/suites`, `GET/PATCH/DELETE /v1/suites/{suiteRef}`
  - Cases: `POST/GET /v1/projects/{projectKey}/test-cases`, `GET/PATCH/DELETE /v1/test-cases/{caseRef}`, `GET /v1/test-cases/{caseRef}/revisions`
  - Tags: `GET /v1/projects/{projectKey}/tags` (distinct tags with usage counts; optional `q` prefix, `limit`)
  - Issue links: `GET/POST /v1/test-cases/{caseRef}/issue-links`, `DELETE /v1/test-cases/{caseRef}/issue-links/{linkId}`
  - Coverage: `GET /v1/issues/coverage`
  - Search: `GET /v1/search/test-cases`, `GET /v1/search/suites`
  - Runs: `POST/GET /v1/projects/{projectKey}/runs`, `GET/PATCH /v1/runs/{runId}`
  - Results: `POST/GET /v1/runs/{runId}/results`, `POST /v1/runs/{runId}/results/batch`
  - CI ingest: `POST /v1/projects/{projectKey}/ingests`, `POST /v1/runs/{runId}/ingests`
  - Unmapped: `GET /v1/runs/{runId}/unmapped-results`
  - Visibility: `GET /v1/test-cases/{caseRef}/history`, `GET /v1/projects/{projectKey}/failing-tests`, `GET /v1/projects/{projectKey}/flaky-tests`
- **Operator** (`gen/openapi/verdict-operator.yaml` → `gen/go/operatorapi`):
  - `GET /admin/v1/healthz` (unauthenticated)
  - `POST/GET /admin/v1/tenants`, `GET /admin/v1/tenants/{tenantId}` (`VERDICT_OPERATOR_KEY` bearer)
- **MCP** (`POST /mcp`, Streamable HTTP via `github.com/modelcontextprotocol/go-sdk`):
  - Served by the same `verdict` binary and mux as REST (not a separate process)
  - Stateless Streamable HTTP (`JSONResponse`); bearer `vrd_…` required (same middleware path as `/v1/*`)
  - Tools call the exact same `internal/service` layer as REST; handlers only decode/encode (`ENG-MCP-3`)
  - Core tools: `list_projects`, `search_test_cases`, `list_tags`, `get_test_case`, `get_issue_coverage`, `get_run_summary`, `get_test_case_history`, `list_unmapped_results`, `get_flaky_tests`, `create_test_case`, `update_test_case`, `link_issue`, `create_test_run`, `submit_test_result`

Handlers are generated `strict-server` adapters on stdlib `net/http`. Public, operator, and MCP handlers mount in one binary behind `internal/auth` middleware.

### Errors & pagination

- 4xx/5xx responses use RFC 7807-inspired `ProblemDetails`. HTTP handlers map service/domain errors through a single `MapError` helper (status, title, sanitized `detail`); validation and client errors populate `detail` from known service sentinels (`invalid`, `conflict`, `payload too large`, …) including ingest size limits (`max <N> bytes`). Raw SQL, driver, and stack internals are never returned. Unmapped strict-handler errors (`return nil, err`) and request bind/decode failures are handled by custom `RequestErrorHandlerFunc` / `ResponseErrorHandlerFunc` on both public and operator mounts: the real error is logged server-side (`slog`) and the client receives a generic `application/problem+json` `ProblemDetails` (`400` or `500`) — never `err.Error()`. HTTP/MCP transport and `internal/apiencode` do not import `internal/store/postgres` (`archtest`); wiring in `cmd/verdict` may.
- Cursor-paginated list endpoints (`GET` test-cases, audit-log, search cases/suites, runs, results, unmapped-results) share store helper `ResolveUUIDCursor` / search cursor decode. A non-empty `cursor` that is malformed, undecodable, or references an ID not visible under the caller's tenant RLS returns **`400 Bad Request`** with `detail` (never silently rewinds to page 1). Empty/omitted `cursor` starts at page 1.

Auth rules:

- Public API and MCP use bearer API tokens only in v1 (no OIDC).
- Operator key and public `vrd_` tokens are not interchangeable: each surface returns `401` for the other credential (including `/mcp`).
- `VERDICT_OPERATOR_KEY` must be non-empty and must not use the `vrd_` prefix; startup fatals via `auth.ValidateOperatorKey`, and middleware treats a `vrd_`-shaped configured key as empty (neither surface authenticates with it).
- HTTP mux construction always wraps handlers with auth middleware (zero-initialized `Options` fails closed; health probes stay open).
- Operator routes are absent from the public OpenAPI document by construction; `/mcp` is intentionally outside OpenAPI.
- Missing, malformed, unknown, expired, or revoked tokens return `401` with no tenant existence hint; revocation is immediate (no positive cache). MCP rejects these at the HTTP transport with the same Problem Details shape as REST.
- Tenant-wide token list/revoke and audit-log reads require an unrestricted tenant admin (`admin` scope and `project_ids` absent / SQL `NULL`). A project-scoped `admin` token (`project_ids` non-nil, including empty) gets `403` on those APIs.
- Public `CreateToken` rejects `actor_type=operator` (`400`), empty `project_ids: []` (`400`), and any mint that widens beyond the caller's allowlist when the caller is project-restricted (`403`). `ProjectIDs != nil` means restricted everywhere (consistent with catalog `AllowedProject`).

Scope matrix helpers live in `internal/auth` (`agent:ro` read-only, `agent:rw` catalog/run writes, `ci:ingest` ingest only, `admin` all tenant ops). `AllowedProject` enforces optional `project_ids` restrictions (callers map deny → `404`) on every project, suite, test case, issue-link, search, and run endpoint. Project create/update/delete require `admin`. Suite/case/issue-link writes require `agent:rw` or `admin` (`agent:ro` / `ci:ingest` → `403`). Issue coverage is readable by `agent:ro`, `agent:rw`, `admin`, and `ci:ingest`. Search requires `agent:ro`, `agent:rw`, or `admin` (`ci:ingest` → `403`). Run reads and visibility (history / failing / flaky) require `agent:ro`, `agent:rw`, or `admin`. Run writes (create/finish/submit results) and CI ingest require `agent:rw`, `admin`, or `ci:ingest` (`ci:ingest` is limited to `source=ci` runs; `agent:ro` → `403`). Listing unmapped results requires `agent:ro`, `agent:rw`, or `admin` (`ci:ingest` → `403`). Result `reporter` is derived from the token (`ci` for `actor_type=ci`, etc.) and never from the request body. MCP tools reuse these same service-enforced rules: read tools succeed for `agent:ro`; write tools return an MCP tool error (`isError: true`, equivalent to `403`) with zero DB mutations.

## Catalog behavior (T-03)

- **Projects:** key `^[A-Z][A-Z0-9]{1,9}$`; duplicate active key in a tenant → `409`; soft delete via `deleted_at`/`deleted_by`; `include_deleted=true` is admin-only. Recreating a previously used key continues `suite_seq`/`case_seq` from the highest prior counters so retained `TS-`/`TC-` codes never collide. Key lookup prefers the live row, then the newest tombstone. Update/delete authorize and mutate by project id. Children of a soft-deleted project are `404` unless an admin read uses `include_deleted=true`.
- **Suites:** nestable via optional `parent_id`; server-assigned immutable codes `TS-<KEY>-<n>` from atomic `projects.suite_seq`; cycle detection on reparent → `400`; reparent and delete lock the live project and suite rows; soft delete rejected with `409` when non-deleted child suites or cases exist; codes never reused.
- **Cases:** optional `suite_id` (nullable after migration `007`); server-assigned immutable codes `TC-<KEY>-<n>` from atomic `projects.case_seq`; ordered `steps` JSONB; status `active|draft|deprecated`; optional case-sensitive `automation_key` unique per project while set (partial unique index `test_cases_automation_key_uidx` from migration `008` — soft delete does **not** free the key; only an explicit `PATCH` that clears `automation_key` to `NULL` frees it for reuse); create/update trim `automation_key` with `strings.TrimSpace` and normalize blank/whitespace-only values to `NULL`; tags trimmed, lowercased, charset-validated (`^[a-z0-9][a-z0-9:_./-]{0,62}$`, max 63 runes, max 32 per case), and deduplicated (first-seen order) on write and on list/search/run filter inputs (invalid → `400`; filter count errors say “per filter”, write errors say “per test case”); `PATCH` with `tags` present is replace-all (`[]` clears); list/search/run filter use repeated `tags` with **AND** semantics (`tc.tags @>` / GIN); `GET /v1/projects/{projectKey}/tags` returns distinct tags with usage counts over non-deleted cases (sort: count DESC, name ASC; optional `q` prefix with literal LIKE metacharacters; `limit` default 50, max 200 with over-max clamped to 200 like search); migration `016` one-shot folds/dedupes live `test_cases.tags` without rewriting `test_case_revisions` and without dropping or truncating tags that still violate charset/length/count — those residuals remain visible in the tag catalog while writes/filters enforce the rules; optimistic concurrency via body `version` and/or `If-Match` (stale → `409`/`412`, including a compare-and-swap race); each create/update appends `test_case_revisions` and `audit_log` in the same tenant transaction. Soft-deleted cases stay readable by ID/code with `include_deleted=true` (admin); `GET .../revisions` remains available after soft delete. **No `requirement_refs`** anywhere in TypeSpec, Go, or DB — external requirements attach only through `issue_links`.
- **Project-scoped tokens:** optional `project_ids` deny → `404` on project/suite/case/issue-link access outside the allowlist; `CreateProject` with a non-nil `project_ids` restriction → `403`. Nil `project_ids` is unrestricted; non-nil (including empty) is restricted.

Suite/case path parameters accept UUID or human code (`suiteRef` / `caseRef`).

## Issue links & coverage (T-04)

### Link model (`REQ-ISS-001`)

Public `IssueLink` fields: `id`, `test_case_id`, `test_case_code`, `provider`, `issue_key`, `link_type` (`requirement` | `bug`), optional `ac_id`, optional `url`, `verification_status` (`verified` | `unverified` | `not_found`), `created_at`, `created_by`.

- `link_type` is Verdict's internal role only: `requirement` for coverage of an external requirement item; `bug` for a defect backlink on a (historically) failing case. External tracker ticket types (bug vs story vs task, etc.) are never inspected or coupled — providers stay opaque slugs.
- Provider slug regex: `^[a-z][a-z0-9-]{1,31}$` (invalid → `400`). Unknown well-formed slugs are accepted as generic (no adapter).
- Key validation is adapter-aware via `internal/issueprovider`:
  - `jira`: `^[A-Z][A-Z0-9]+-[0-9]+$`
  - `github`: `^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+#[1-9][0-9]*$`
  - Generic / other providers: non-empty trimmed key up to 256 chars
- Optional `url` must be absolute `http://` or `https://`. Empty `ac_id` is stored as `NULL`.
- Create requires `link_type` (breaking pre-release contract). A case may hold both a `requirement` and a `bug` link to the same `(provider, issue_key[, ac_id])`.

Persistence keeps DB columns `external_key` / `external_url` (mapped to API `issue_key` / `url`). Migration `009_issue_links_extensions.sql` adds `ac_id` and `verification_status`, replaces the closed provider CHECK with the slug regex. Migration `017_issue_links_link_type.sql` adds `link_type` (backfill existing rows to `requirement`), unique-indexes active rows on `(tenant_id, test_case_id, provider, external_key, link_type, COALESCE(ac_id, ''))`, and indexes coverage on `(tenant_id, link_type, provider, external_key)`.

### M:N soft-unlink (`REQ-ISS-002`)

- `GET /v1/test-cases/{caseRef}/issue-links` — active links; optional `link_type` filter (`agent:ro`/`agent:rw`/`admin`; `ci:ingest` → `403`)
- `POST /v1/test-cases/{caseRef}/issue-links` — attach (`agent:rw`/`admin`). Idempotent among active rows on `(provider, issue_key, link_type, COALESCE(ac_id, ''))` → `200` with existing link. Soft-unlinked history is retained; re-linking inserts a fresh active row (`201`) and appends `audit_log` (`issue_link.create` with `link_type`).
- `DELETE /v1/test-cases/{caseRef}/issue-links/{linkId}` — soft-unlink sets `deleted_at`/`deleted_by` and writes `audit_log` (`issue_link.delete` with `link_type`) in the same tenant transaction (`204`). Link must belong to `{caseRef}` else `404`. Soft-deleted projects/cases hide children (`404`). Historical bug links remain as soft-unlinked rows after external close / unlink.

### Coverage (`REQ-ISS-003`, `REQ-ISS-005` AC2)

`GET /v1/issues/coverage` query params: required `issue_key`; optional `provider`, `link_type` (default `requirement`), `ac_id`, `branch`, `last_n` (1..50). Response includes `link_type`. Readable by `agent:ro`, `agent:rw`, `admin`, and `ci:ingest`. Project-restricted tokens only see allowed projects. Soft-deleted projects, cases, and links are excluded. **Bug links never count as requirement coverage**; pass `link_type=bug` for a defect-backlink summary. Bare-key `409` provider resolution uses the same `link_type` filter.

Bare `issue_key` resolution within the caller's visible scope (for the requested `link_type`):

- single matching provider → `200` with that provider
- multiple providers → `409` with sorted `candidate_providers`
- no active links → `200` with empty `cases` and zeroed summary counts

Per linked case, `latest_status` is taken from current (`is_current`) `test_results` joined to non-deleted `test_runs` on the requested branch (default: `main` or `master`), or `"not-run"` when absent. A case linked to the same issue under multiple `ac_id` values appears once. Optional `last_n_statuses` are the most recent N current results newest-first, including the latest. Summary counts: `total_cases`, `passed`, `failed`, `blocked`, `skipped`, `retest`, `error`, `not_run`.

Search (`GET /v1/search/test-cases`, MCP `search_test_cases`) matches active `issue_links.external_key` for **both** link roles by default (finding a case via its bug key is intentional); there is no `link_type` search facet yet.

MCP: `link_issue` requires `link_type`; `get_issue_coverage` defaults to `requirement` and accepts optional `link_type`.

### Provider adapters (`REQ-ISS-004`, `REQ-ISS-005`)

`internal/issueprovider.IssueProvider` is read-only:

- `Name() string`
- `ValidateKey(issueKey string) error`
- `Verify(ctx, issueKey) (VerificationResult, error)`

`Registry` ships built-in key validators for `jira` and `github`. Custom adapters register by slug with zero schema/API changes. Missing adapters, missing credentials, `not_found`, and tracker outages never fail a write: status becomes `unverified` or `not_found` as appropriate. **No writeback methods** exist on the interface.

## Test runs & results (T-06)

### Create with frozen scope (`REQ-RUN-001`, `REQ-RUN-002`)

`POST /v1/projects/{projectKey}/runs` freezes the matching **active** (`status=active`, `deleted_at IS NULL`) case set into append-only `test_run_expected_cases` in the same tenant transaction as the run row.

Scope (exactly one form):

- `suite_ref` — suite and all descendant suites via recursive CTE (`scope_kind=suite`)
- `case_ids` — explicit UUID list in the same project (`scope_kind=cases`); empty list → `400`; missing/other-project/other-tenant/deleted/non-active → `404`
- `filter` — tags (and optional `status=active`) over the project (`scope_kind=filter`); empty filter (no tags and no status) → `400`
- omit all of the above — whole project (`scope_kind=project`)

Cases created or activated after creation are never added. Deprecating or soft-deleting a case after creation leaves it in that run's snapshot; a new run with the same scope excludes it. Runs whose project is soft-deleted are `404` on get/list/finish/result endpoints.

Run fields: `name`, `source` (`manual`|`ci`), `status` (`running`|`finished`), optional `branch` / `commit_sha` / `release` / `pipeline_url` (stored as `git_branch` / `git_sha` / `release` / `ci_url`), `started_at`, `finished_at`, plus summary counts.

### Results (`REQ-RUN-003`..`006`)

Manual and CI use the same endpoints and identical result shapes; they differ only in run `source` and result `reporter`.

- `POST /v1/runs/{runId}/results` — single submit
- `POST /v1/runs/{runId}/results/batch` — atomic all-or-nothing batch
- Statuses: `passed`|`failed`|`skipped`|`blocked`|`error` (invalid → `400`)
- Optional `duration_ms`, `notes`, `error_message`, `artifact_url`, `step_results`
- Identify the case by `case_id` or `case_code` from the frozen snapshot; outside the snapshot → `400` Problem Details (`REQ-RUN-006`)
- `reporter` (`human`|`agent`|`ci`) is derived from the authenticated token's `actor_type` and is never taken from the request body

Resubmission for the same `(run_id, case_id)` inserts a new row with `is_current=true` after marking the prior current row `is_current=false` / `superseded_by` in the same tenant transaction (migration `011` grants column-level `UPDATE (is_current, superseded_by)` only; prior row content is never overwritten and `DELETE` remains revoked). Duplicate `case_id` items in one batch are allowed: later items supersede earlier ones and the `201` response reloads `is_current`/`superseded_by` so flags match the committed state. An audit entry (`test_result.supersede` or `test_result.create`) is written; the current-result count for that case stays 1.

### Completion & reads (`REQ-RUN-007`)

- `PATCH /v1/runs/{runId}` with `status=finished` sets `finished_at`; late results remain accepted, audited, and reflected in summary counts (`expected`, `passed`, `failed`, `skipped`, `blocked`, `error`, `untested`/`not_run`, `unmapped_count`, plus `untested_cases`). Summary counts only current results whose case is in the frozen snapshot; `unmapped_count` is the count of current `unmapped_results` rows for the run.
- `GET /v1/runs/{runId}` returns the run with summary and the not-run list (`untested_cases` / `not_run`) — expected snapshot minus cases with a current result (REQ-VIS-001). Counts sum to the frozen expected set size. List pages omit `untested_cases` (empty array) for pagination cost.
- `GET /v1/projects/{projectKey}/runs` supports `branch` / `source` / `status` filters and cursor pagination
- `GET /v1/runs/{runId}/results` returns current revisions by default; `include_superseded=true` returns full history

## Visibility & analytics (T-08)

Informational only — no endpoint returns a CI pass/fail gate decision (REQ-VIS-005).

- `GET /v1/test-cases/{caseRef}/history` — current results for a case across runs, newest first; optional `branch`, `limit` (default 20, max 100). Each entry includes `run_id`, `source`, `branch`, `commit_sha`, `status`, `reporter`, `recorded_at`. Manual and CI share the same shape (REQ-VIS-002). Requires `agent:ro` / `agent:rw` / `admin`.
- `GET /v1/projects/{projectKey}/failing-tests` — cases whose **latest** current result (optional `branch`) is `failed` or `error` (REQ-VIS-003). A case that failed then passed is omitted; one that passed then failed is listed.
- `GET /v1/projects/{projectKey}/flaky-tests` — cases with both `passed` and (`failed` or `error`) among their last `window` current results (default 10, max 50); optional `branch` (REQ-VIS-004). Skipped/blocked-only flips are not flaky. Strictly tenant- and project-scoped.

Migration `014_visibility_indexes.sql` adds indexes for case history, current results by run/case, expected-case code order, and project/branch run listing so history/failing/flaky/search/coverage stay fast at dogfooding scale (REQ-OPS-004). E2E `e2e.ops.performance_100k_cases` bulk-loads via `COPY` with default `VERDICT_PERF_CASE_COUNT=1000` for CI; set `VERDICT_PERF_CASE_COUNT=100000` for the full p95 budgets (search < 200 ms, coverage < 300 ms).

Backup/restore (REQ-OPS-005): `deploy/backup.sh` dumps with ownership/ACL preserved; restore steps are in `deploy/README.md`. E2E `e2e.ops.backup_restore` runs `pg_dump` → restore into a fresh database → smoke checks on restored rows.

## CI ingest & unmapped results (T-07)

### Endpoints (`REQ-ING-001`..`007`)

- `POST /v1/projects/{projectKey}/ingests` — one-shot: create a `source=ci` **project-scoped** run and ingest the report **atomically** in one tenant transaction (create + frozen snapshot + matched/unmapped rows + audit). Persistence failure rolls back the empty run so retries never leave orphans. Optional body metadata: `name`, `branch`, `commit_sha`, `release`, `pipeline_url`, `finish`. Query `non_fatal` defaults to **true**.
- `POST /v1/runs/{runId}/ingests` — append a report to an existing run. Query `non_fatal` defaults to **false**.
- `GET /v1/runs/{runId}/unmapped-results` — cursor-paginated unmapped entries (`include_superseded` optional)

Request body: JSON with `format` (`junit`|`robot`), `xml` (raw report string), optional `key_rule` (`classname_name` default | `name`; applied for JUnit, ignored for Robot, but any other value is always **400**), optional `finish`.

### Mapping

- **JUnit** (`REQ-ING-001`): accepts both `<testsuites><testsuite><testcase>` and root `<testsuite><testcase>` (Playwright, Maestro, Gradle, XCTest, Go/gotestsum, pytest variants). Default `automation_key` is `classname.name` when `classname` is non-empty, else `name` (`key_rule=name` always uses `name`). Status: `<error>` → `error`, `<failure>` → `failed`, `<skipped>` → `skipped`, else `passed`. Duration from `time` (seconds → `duration_ms`); failure/error message+body stored as `error_message`. Declared XML charsets (`ISO-8859-1`, `windows-1252`, `UTF-16`, …) are accepted as a passthrough because the JSON request body is already UTF-8.
- **Robot** (`REQ-ING-002`): `<robot>` → nested `<suite>` → `<test>` → `<status status="PASS|FAIL|SKIP|NOT_RUN">`. Long name `Root.Sub.TestName` is the `automation_key`. PASS → passed, FAIL → failed, SKIP/NOT_RUN → skipped; any other status → failed. Duration prefers modern `elapsed` (strict float seconds via `ParseFloat` → `duration_ms`) when finite and within `int64` after ×1000; negative `elapsed` clamps to `0` and still counts as usable (no fallback). Non-numeric, partial junk (`1.5 junk`), `NaN`/`Inf`, and overflow reject `elapsed` so legacy `elapsedtime` (integer milliseconds; negatives clamp to `0`) can apply. When neither attribute yields a usable value, duration is left unset. Same charset passthrough as JUnit.
- Matched keys resolve against `test_run_expected_cases.automation_key` for the run (never auto-creates cases). Unknown keys go to `unmapped_results` (`REQ-ING-003`).

### Duplicates, idempotency, non-fatal CI, limits

- Duplicate `automation_key` values within one report collapse to one row: worst status wins (`error` > `failed` > `blocked` > `skipped` > `passed`) with `duplicate=true` and `occurrence_count=N` on both `test_results` and `unmapped_results` (`REQ-ING-004`).
- Re-ingesting an identical payload into the same run is idempotent on `(run, case)` and `(run, unmapped automation_key)`: unchanged current rows are skipped so current matched/unmapped counts stay stable (`REQ-ING-005`). Each attempt still appends a `ci_ingests` row and `ci_ingest.create` audit.
- `finish=true` marks the run finished (`finished_at`, `status=finished`, response `finished=true`) only when the ingest stored at least one matched or unmapped entry, or when an idempotent re-ingest finds valid entries already present as unchanged current rows. Reports whose entries were all skipped/invalid leave the run `running` and return `finished=false`.
- With `non_fatal=true`, malformed XML, XXE/DTD rejection, partially invalid reports (valid entries still stored; skipped entries become `warnings`), and unknown project/run return **200** with structured `errors`/`warnings`. Unsupported `format` / `key_rule` are request validation errors and always return **400**, even when `non_fatal=true`. Auth failures remain **401**/**403**. Oversized payloads always return **413** and store nothing (`REQ-ING-006`, `REQ-ING-007`).
- Max XML string size defaults to **10 MiB**, overridable via `VERDICT_INGEST_MAX_BYTES` / `PublicAPI.IngestMaxBytes` (tests may set a small limit). Payloads containing `<!DOCTYPE` or `<!ENTITY` are rejected without entity expansion.

### Storage

Migration `012` adds `duplicate` / `occurrence_count` on `test_results`, evolves `unmapped_results` to `automation_key` + revision flags (`is_current` / `superseded_by`) with the same column-level `UPDATE` + immutability trigger pattern as `test_results`, and unique-indexes current rows on `(tenant_id, run_id, automation_key)`.

## Search (T-05)

### Endpoints (`REQ-SRCH-001`..`006`)

- `GET /v1/search/test-cases` — cross-project faceted case search (`agent:ro`/`agent:rw`/`admin`; `ci:ingest` → `403`)
- `GET /v1/search/suites` — cross-project suite search by code prefix and name substring (same scopes)

Query params for cases (all combinable): optional `q`, `project` (key or UUID), `suite` (code or UUID), `include_descendants` (default `true`), `status`, `issue_key`, `provider`, `tags` (multi-value AND after lowercase normalize; `tags=a&tags=b`), `has_automation`, `limit` (default 50, max 200), `cursor`.

### Matching & ranking

- Tokenization uses PostgreSQL `'simple'` (no English stemming) so mixed English/Russian and identifiers like `BCKND-426` / `signup_onboarding` match intact.
- Case codes match via prefix/exact `ILIKE` only (never mid-string), so `ANDR-17` can hit an active issue link without colliding with `TC-ANDR-17`.
- Match predicate (built by `buildCaseSearchMatchSQL` / rank by `buildCaseSearchRankSQL`) ORs three arms: weighted FTS (`plainto_tsquery('simple', q)` / `@@` on `search_tsv` plus live issue-key tsv), escaped `ILIKE` substrings restricted to indexed fields (`title`, `code` prefix, `automation_key`, `tags`, active issue-key exact/prefix), and word-level `pg_trgm` fuzzy matching (`<%`) on indexed `title`, `automation_key`, and active issue keys. Body fields (`preconditions`, `expected_result`, `description`, `steps`) are **not** scanned with `ILIKE` — they match only via weighted `search_tsv` FTS so GIN indexes can satisfy `q` without body-wide sequential scans. Special characters are parameterized/escaped and always return `200`.
- Fuzzy matching runs only when the trimmed query has at least 3 Unicode runes. Inside the read transaction the store sets `pg_trgm.word_similarity_threshold = 0.4` (via `set_config(..., true)`) so GIN `gin_trgm_ops` indexes can accelerate `<%` while still accepting 1-edit typos on short words (e.g. `tenat` → `tenant`; default threshold `0.6` is too strict). After the indexable `<%` probe, a token-vs-token recheck splits both `$q` and the column on non-alnum and requires **every** non-empty query token to match some column token: tokens with `len ≥ 3` need `|len(tw)-len(qw)| ≤ 2` and `word_similarity(qw, tw) ≥ 0.4`; shorter tokens need case-insensitive equality. At least one query token must be `len ≥ 3`. That rejects issue-key queries such as `ANDR-17` (tokens `ANDR`, `17`) falsely matching unlinked titles like `Android login` (`|4-7|=3`) or `andr filler` (`17` has no partner), while `tenat`↔`tenant` and multi-token typos like `tenat isolaton` still pass. Whole-title `similarity` / `%` is not used (multi-word titles score too low).
- Weighted `search_tsv` (migration `010`): `A` automation_key, `B` title, `C` preconditions/expected_result/description, `D` steps JSON text — backed by `test_cases_search_tsv_idx` (GIN). Trigram GIN indexes cover `ILIKE` / `<%` on `title`, `code`, `automation_key`, and active `issue_links.external_key` (migrations `004` / `010`); tags use escaped `ILIKE` plus `test_cases_tags_gin_idx` for the exact tag facet (`array_to_string` is not immutable for generated columns). Active issue keys are joined live into rank weight `A`. Identifier/title boosts rank above step-body-only hits.
- Ranking order with `q`: discrete identifier / `ILIKE` field boosts (exact code/automation/issue key, then prefix/`ILIKE` floors) dominate; `ts_rank_cd` contributes a continuous FTS score; fuzzy-only hits add a small continuous `word_similarity * {0.05,0.04}` term kept well below those `ILIKE` floors, with deterministic `updated_at DESC, id DESC` tie-break for cursor pagination.
- Soft-deleted projects, cases, suites, and issue links are excluded. Reads use live tables / generated `search_tsv` (read-your-writes).
- Without `q`, order is `updated_at DESC, id DESC`; with `q`, `rank DESC, updated_at DESC, id DESC`. Cursors are opaque base64url JSON.

## Code generation pipeline

1. `tsp compile` for `api/public` and `api/operator` with `@typespec/openapi3` (`openapi-versions: ["3.0.0"]`, `warn-as-error: true`, `operation-id-strategy: explicit-only`, `omit-unreachable-types: true`).
2. `go tool oapi-codegen` with `models`, `client`, `std-http-server`, `strict-server`, `resolve-type-name-collisions: true`.
3. Zero OpenAPI post-processing or stripping scripts. `internal/apigen` asserts bidirectional OpenAPI ↔ mux coverage for both specs, OpenAPI 3.0 shape (BearerAuth, ProblemDetails, key paths, no operator leak into public), and that generated `StrictServerInterface` methods match every `operationId`.

## Storage (PostgreSQL 16)

### Roles

1. **Admin** (`VERDICT_ADMIN_DATABASE_URL`, optional): `-bootstrap-roles` creates `verdict_migrator` / `verdict_app`, NOLOGIN helpers `verdict_auth` / `verdict_operator`, grants `CONNECT`/schema privileges, and installs `pg_trgm`. Requires a **superuser**, or the **database and `public` schema owner with `CREATEROLE`**. `CREATEROLE` alone cannot finish those grants or `CREATE EXTENSION`. When CONNECT/schema privileges (including helper `USAGE`/`CREATE` and migrator membership) already match the expected state, bootstrap continues even if the admin cannot re-`GRANT` or `REVOKE` them. Helper `CREATE` is retained until every entry in `helperSchemaPublicDDLMigrations` is recorded in `schema_migrations`; if the admin cannot read that table, the migrator DSN is used for the version check. `postgres.Open` re-runs helper grants after `Migrate` so CREATE is revoked once those migrations finish.
2. **Migrator** (`VERDICT_MIGRATOR_DATABASE_URL`, required): applies embedded SQL migrations. Owns schema objects. No `TRUNCATE`. No `BYPASSRLS`.
3. **App** (`VERDICT_APP_DATABASE_URL`, required): runtime pool must authenticate as `verdict_app` for both `session_user` and `current_user`. Startup asserts non-superuser / no `BYPASSRLS` and rejects privileged `SET ROLE` overlays.
4. **Helpers** (`verdict_auth`, `verdict_operator`): NOLOGIN, no `BYPASSRLS`. Own narrowly-scoped `SECURITY DEFINER` functions (`SET search_path = pg_catalog, public`). Function ACLs revoke `PUBLIC EXECUTE` and grant `EXECUTE` only to `verdict_app` — never cross-tenant table `SELECT`. Helpers keep `USAGE` on `public` after bootstrap; `CREATE` is granted only while any helper schema-public DDL migration is still pending (`005` OWNER TO, `006`/`015` `SET ROLE` + `CREATE OR REPLACE` — listed in `helperSchemaPublicDDLMigrations`), then admin `EnsureHelperRoles` revokes it after migrate (migrator cannot revoke admin-granted schema privileges). PostgreSQL 16 requires schema `CREATE` even to replace an existing helper-owned function.

Token lookup before `app.tenant_id` is known uses `lookup_api_token_by_hash(p_token_hash)`. Lookup succeeds only for **active** tokens: `revoked_at IS NULL`, `expires_at` null or still in the future, and tenant `active` / not soft-deleted. Migration `015` filters revoked and expired rows in SQL so unknown, revoked, and expired hashes all return no row and share the same middleware miss path (DB index hit vs miss can still differ slightly in wall time). Operator tenant create/list/get use `operator_create_tenant` / `operator_list_tenants` / `operator_get_tenant`. Creating a tenant whose slug already exists is a conflict unless that tenant has no tokens yet (single-mode bootstrap / recovery), in which case the operator call issues the initial admin token. That recovery path locks the tenant row so concurrent callers cannot mint more than one initial admin token. `last_used_at` updates run inside `WithTenant` after tenant resolution; failures are logged via `slog` with `token_id` / `tenant_id` only (never the bearer secret).

Lookup/storage errors during authentication return `503`; missing, malformed, unknown, expired, revoked, or inactive-tenant tokens return `401`.

### Runtime app pool

`postgres.Open` builds the `verdict_app` pool with explicit defaults (overridable via env or `Config` fields):

| Setting | Default | Env override |
|---|---|---|
| `MaxConns` | 16 | `VERDICT_DB_MAX_CONNS` |
| Connect timeout | 5s | `VERDICT_DB_CONNECT_TIMEOUT` (Go duration or seconds) |
| `statement_timeout` | 30s | `VERDICT_DB_STATEMENT_TIMEOUT` |
| `MaxConnIdleTime` | 5m | `VERDICT_DB_MAX_CONN_IDLE_TIME` |
| `MaxConnLifetime` | 1h | `VERDICT_DB_MAX_CONN_LIFETIME` |
| `HealthCheckPeriod` | 1m | `VERDICT_DB_HEALTH_CHECK_PERIOD` |

Invalid non-empty env values fail startup. Graceful HTTP shutdown errors are logged via `slog` (not discarded).

### Deployment modes (`REQ-TEN-005`)

| Variable | Meaning |
|---|---|
| `VERDICT_MODE` | `multi` (default when empty) or `single` |
| `VERDICT_DEFAULT_TENANT_SLUG` | Required when `VERDICT_MODE=single` |
| `VERDICT_OPERATOR_KEY` | Required operator bearer secret (must not use `vrd_` prefix) |
| `VERDICT_INGEST_MAX_BYTES` | Optional max CI report XML size in bytes (default 10485760 / 10 MiB) |
| `VERDICT_DB_MAX_CONNS` | Optional runtime pool max connections (default 16) |
| `VERDICT_DB_CONNECT_TIMEOUT` | Optional connect timeout (default `5s`) |
| `VERDICT_DB_STATEMENT_TIMEOUT` | Optional PostgreSQL `statement_timeout` (default `30s`) |
| `VERDICT_DB_MAX_CONN_IDLE_TIME` | Optional idle connection lifetime (default `5m`) |
| `VERDICT_DB_MAX_CONN_LIFETIME` | Optional max connection lifetime (default `1h`) |
| `VERDICT_DB_HEALTH_CHECK_PERIOD` | Optional pool health-check period (default `1m`) |

`Store.WithTenant(ctx, tenantID, fn)` sets transaction-local `app.tenant_id`. All catalog, issue-link, search, and run queries run inside `WithTenant`.

In `VERDICT_MODE=single`, startup trims `VERDICT_DEFAULT_TENANT_SLUG`, seeds the default tenant if needed, and, when that tenant has no tokens, issues an initial `admin` bearer secret and prints it once to the process log. Concurrent first starts serialize on the tenant row; only the winner receives the secret.

### Domain schema

- `tenants` — operator-managed registry
- `api_tokens` — `token_hash` (SHA-256 hex), `actor_type`, `scopes`, optional `project_ids`, soft-revoke via `revoked_at` / `revoked_by` (never physical delete); migration `013` column `UPDATE` on `revoked_at`/`revoked_by`/`last_used_at` only for `verdict_app`, plus `BEFORE UPDATE OR DELETE` trigger blocking credential/identity mutation, un-revoke, `revoked_by` without/after revoke, non-monotonic `last_used_at`, and physical delete
- `projects` — per-tenant keys; `suite_seq` / `case_seq` monotonic counters
- `test_suites` — nestable tree; codes `TS-<KEY>-<n>`
- `test_cases` — codes `TC-<KEY>-<n>`; nullable `suite_id` (migration `007`); `automation_key` reserved across soft delete (migration `008`); `steps` JSONB; weighted `search_tsv` generated column (migration `010`); `current_revision`; no `requirement_refs`
- `test_case_revisions` — append-only JSON snapshots; migration `013` `BEFORE UPDATE OR DELETE` immutability trigger (in addition to grant-only protection)
- `issue_links` — tracker-agnostic links (`provider`, `external_key`, `link_type` `requirement|bug`, optional `ac_id`/`external_url`, `verification_status`; soft-unlink via `deleted_at`/`deleted_by`; migrations `009` / `017`); trigram index on active `external_key` (migration `010`)
- `test_suites` — trigram indexes on `code`/`name` (migration `010`)
- `test_runs` — unified runs (`source` manual|ci; `status` running|finished; nullable `suite_id`; `scope_kind` / `scope_filter`; `started_at` / `finished_at`; migration `011`). Migration `011` disables FORCE RLS for backfill, rewrites legacy `open`/`completed`/`cancelled` to `running`/`finished` and leftover `mixed` source to `ci`, then restores FORCE RLS
- `test_run_expected_cases` — append-only frozen snapshot (`SELECT`/`INSERT` only for `verdict_app`)
- `test_results` — revision rows with `is_current` / `superseded_by` / `reporter` / richer payload fields; statuses include `error` (and legacy `retest` for coverage); `SELECT`/`INSERT` and column `UPDATE` on `is_current`/`superseded_by` only for `verdict_app` (no `DELETE`); migration `011` collapses legacy duplicate rows per `(run, case)` to one current revision before the unique index; coverage reads filter `is_current`
- `ci_ingests` — append-only ingest attempt log (`format`, `payload_sha256`, matched/unmapped counts)
- `unmapped_results` — append-only unknown-key revisions (`automation_key`, `raw_name`, `duplicate`, `occurrence_count`, `is_current` / `superseded_by`); migration `012` column `UPDATE` on `is_current`/`superseded_by` only for `verdict_app` (no `DELETE`)
- Visibility indexes (migration `014`) — `test_results_case_history_idx`, `test_results_run_case_current_idx`, `test_run_expected_cases_run_code_idx`, `test_runs_project_branch_started_idx`
- `audit_log` — append-only with `actor`, `actor_type`, `action`, `entity_type`, `entity_id`, `details`; migration `013` `BEFORE UPDATE OR DELETE` immutability trigger (in addition to grant-only protection)

Catalog mutations write audit rows (`project.*`, `suite.*`, `test_case.*`) in the same database transaction as the change. Case create/update also inserts a `test_case_revisions` row. Issue-link create/unlink write `issue_link.create` / `issue_link.delete`. Run create/finish and result create/supersede write `test_run.create` / `test_run.finish` / `test_result.create` / `test_result.supersede`. CI ingest writes `ci_ingest.create` plus matched/unmapped create/supersede audits; optional finish via ingest also writes `test_run.finish` **only** when the run actually transitions from `running` to `finished` (shared `finishRunTx`; repeated finish / `finish=true` re-ingest is idempotent and does not duplicate the audit row).

### Enforcement

Every tenant-owned table keeps `ENABLE` + `FORCE ROW LEVEL SECURITY` and tenant isolation policies for `verdict_app`. Helper-role policies exist only to back the SECURITY DEFINER functions above. Runtime grants remain: mutable tables `SELECT/INSERT/UPDATE` (with column-level `UPDATE` where noted); append-only tables `SELECT/INSERT`; zero `DELETE` / `TRUNCATE` for `verdict_app`. Database triggers additionally reject `UPDATE`/`DELETE` on `audit_log`, `test_case_revisions`, and forbidden `api_tokens` mutations even if a role somehow holds broader privileges.

`internal/archtest` confines `pgx` / `database/sql` to `internal/store/postgres` (and `test/`), and forbids `internal/server`, `internal/transport`, `internal/apiencode`, and `internal/auth` from importing `internal/store/postgres` or those drivers in production sources.

## Packaging

- Multi-stage `Dockerfile` (with `.dockerignore` excluding host `node_modules`, `gen/`, dumps, and secrets): Node 22 emits OpenAPI, Go builds the binary, runtime is `distroless/static-debian12:nonroot` (`ENTRYPOINT ["/verdict"]`; compose `command` is args-only such as `["-bootstrap-roles"]`; `-healthcheck` probes local `/healthz`)
- `compose.yml` is the local developer stack: `postgres:16-alpine`, `-bootstrap-roles`, and `VERDICT_OPERATOR_KEY` with host-published ports
- `deploy/` is the generic single-node production template: internal Postgres + Verdict (default image `ghcr.io/<owner>/<repo>:main`), Caddy reverse proxy with `{$API_DOMAIN}`, `.env.example`, `postgres-init.sh` (first-boot roles/`pg_trgm`), `backup.sh` (preserves ownership/ACL; parses needed Compose `.env` keys without sourcing), `smoke.sh`, and `deploy/README.md` (GHCR auth / private package notes)
- `.github/workflows/release-image.yml` builds and pushes `ghcr.io/<owner>/<repo>` on `main` (`main`, `sha-<short>`), stable `v*` tags (`vX.Y.Z` plus `latest`; prerelease tags with `-` do not move `latest`), and `workflow_dispatch` (always emits a branch/sha tag)

## CI baseline

GitHub Actions workflows pin third-party actions to full 40-character commit SHAs, declare least-privilege `permissions`, and run generate-drift checks, `gofmt -l` on tracked Go sources, `go vet`, race tests with coverage gate (≥ 70%), golangci-lint, govulncheck, gosec, CodeQL (`go` + `actions`), dependency review, Postgres 16 E2E, `scripts/no-leak.sh`, and GHCR image publish on release triggers. Local `make check` also runs `fmtcheck`.

### Dogfooding E2E JUnit ingest

The `postgres e2e` job:

1. Runs `go test -json -race -count=1 -tags=e2e ./test/e2e/...`, captures NDJSON + stderr, converts with in-repo `cmd/junitconv` into `e2e-junit.xml` (atomic temp+rename; uploaded as a workflow artifact). The step keeps conversion under `set +e`, then exits with the `go test` code when non-zero (else the converter exit code).
2. Maps tests to Verdict `automation_key` values for ingest `key_rule=name`: `verdict:automation_key=` log markers (including `go test` `file:line:` prefixes; multiple markers emit multiple cases without double-counting suite elapsed), else leaf name when it is already `e2e.*`, else fallback `<shortpkg>.<TestName>` with `/` → `.`. TC-TMS numbers in subtest names are not used for mapping because some E2E names reuse codes for different catalog behavior. `go test -json -race` can emit `Action=pass` for a test whose Output contains a race report; the converter records that case as failed. Package-level `fail` / `build-fail` events (no `Test` name) with captured `output` / `build-output` materialize `e2e.ci.package_failure` or `e2e.ci.build_failure`. When `-test-exit` is non-zero and the parsed report still has `failures+errors==0` (empty/corrupt NDJSON, tool crash), the converter emits `e2e.ci.test_runner_failure` (optional stderr tail) so `always()` ingest never posts an all-green run after a red `go test`. The job reprints `output` and `build-output` lines so assertion/build failures stay visible in the log.
3. The ingest step always runs after E2E (`if: always()`) with step-scoped secrets. `scripts/ci-ingest-junit.sh` skips when `VERDICT_API_URL` / `VERDICT_CI_TOKEN` / `VERDICT_PROJECT_ID` are unset, and only writes URL-free `verdict-ingest.json` on HTTP 2xx (setting `steps.ingest.outputs.wrote`). Posts to `POST /v1/projects/{projectKey}/ingests?non_fatal=true` with `format=junit`, `key_rule=name`, plus `branch` / `commit_sha` / `pipeline_url` / `finish=true`. Project key comes from `vars.VERDICT_PROJECT_KEY` (default `TMS`). `continue-on-error: true`; never prints tokens or the API base URL. `ci:ingest` tokens cannot call `GET /v1/projects` (catalog read requires `agent:ro`+); the project-key path avoids that.
4. On same-repo `pull_request` events when `steps.ingest.outputs.wrote == true`, `cmd/cisummary` merges JUnit pass/fail/skip tallies with ingest unmapped/run id into `verdict-pr-summary.md` (HTML marker `<!-- verdict-ci-summary -->`; `run_id` sanitized for Markdown). A SHA-pinned `actions/github-script` step create-or-updates a single PR comment (`continue-on-error: true`, job `pull-requests: write`). The real E2E step exit code is never gated on ingest or comment outcomes.
5. Unit CI enforces ENG-E2E-2 via `internal/tmscatalog`: every embedded active catalog `automation_key` must appear in a real `declareAutomationKey` call under `test/e2e/` (AST walk; comments ignored), and every declared key must map 1:1 to Active (no orphans).
