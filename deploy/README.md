# Deploy (single-node Compose template)

Generic production-oriented stack: Postgres 16, Verdict API (GHCR image), and Caddy TLS edge.

## Quick start

```bash
cd deploy
cp .env.example .env
# Edit every CHANGE_ME_* value, then:
docker compose -f compose.prod.yml up -d
./smoke.sh "https://${API_DOMAIN}"
```

Only Caddy publishes host ports `80`/`443`. Postgres and Verdict stay on the internal Docker network.

## Container image (GHCR)

Default image tag is `ghcr.io/barzoj-co/verdict:main`, matching tags published on every push to `main` (see `.github/workflows/release-image.yml`). Pin `VERDICT_IMAGE` to a release tag (`vX.Y.Z`) or `sha-...` for production.

**Private packages:** a newly published GHCR package is private by default. Before the first pull, either:

1. Make the package public in GitHub Packages settings, or
2. Authenticate the host: `echo "$GITHUB_TOKEN" | docker login ghcr.io -u USERNAME --password-stdin`

Anonymous `docker compose pull` fails until one of those is done.

## Secrets and Compose `$` expansion

Compose expands `$` sequences in `deploy/.env`. Generate alphanumeric or hex secrets so `$` never appears:

```bash
openssl rand -hex 32
```

If a value must contain `$`, escape each one as `$$`.

## Role bootstrap privileges

`-bootstrap-roles` (and `postgres-init.sh` on first volume init) create `verdict_migrator` / `verdict_app` / helper roles and install `pg_trgm`.

`VERDICT_ADMIN_DATABASE_URL` must be a **superuser**, or the **database and `public` schema owner with `CREATEROLE`**. `CREATEROLE` alone cannot `GRANT CONNECT` on the database, grant schema privileges, or `CREATE EXTENSION`.

Runtime `VERDICT_APP_DATABASE_URL` must authenticate as `verdict_app` for both `session_user` and `current_user` (non-superuser, no `BYPASSRLS`). `SET ROLE` overlays from a privileged login are rejected at startup.

## Backups and restore (REQ-OPS-005)

```bash
./backup.sh
```

`backup.sh` parses only `POSTGRES_DB`, `POSTGRES_USER`, `BACKUP_DIR`, and `RETENTION_DAYS` from `deploy/.env` when present (override path with `ENV_FILE`). The file is parsed as Compose `.env` (including `$$` → `$`); it is not `source`d or executed as a shell script. Explicit non-empty environment variables win over the file. Dumps land in `./backups/` as `verdict-*.sql.gz` (gitignored).

Dumps preserve ownership and ACL (`GRANT`/`REVOKE`) so `verdict_app` / `verdict_migrator` privileges survive restore. `pg_dump` does **not** create roles: before restoring onto an empty cluster, create the login roles (or run first-boot init / `-bootstrap-roles`) so ownership statements can apply.

### Restore steps

1. Stop Verdict (and optionally Postgres clients) so the restore is quiescent.
2. On an empty cluster, create roles and extensions first (`postgres-init.sh` or `verdict -bootstrap-roles` against a fresh database).
3. Recreate the target database if needed, then restore:

```bash
gunzip -c ./backups/verdict-YYYYMMDDTHHMMSSZ.sql.gz \
  | docker compose -f compose.prod.yml exec -T postgres \
    psql -U "$POSTGRES_USER" "$POSTGRES_DB"
```

4. Start Verdict and run `./smoke.sh "https://${API_DOMAIN}"` (or hit `/healthz` + a scoped catalog/run read).
5. Automated verification: E2E `e2e.ops.backup_restore` (`TC-TMS-66`) dumps with `pg_dump`, restores into a fresh database, and checks restored catalog/result rows.

## Compose notes

- Postgres healthcheck probes TCP (`pg_isready -h 127.0.0.1`) so the service is not marked healthy while `/docker-entrypoint-initdb.d` scripts are still running.
- Verdict `command` is args-only (`["-bootstrap-roles"]`); the image `ENTRYPOINT` is already `/verdict`.
