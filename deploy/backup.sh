#!/usr/bin/env bash
# Dump the Compose Postgres database to a gzipped SQL file and prune old backups.
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$SCRIPT_DIR"

# Load Compose env (deploy/.env) when present. Explicit shell exports still win:
# values already set in the environment are left unchanged (set -a + source skips
# overriding only if the file uses :- defaults; we source after capturing overrides).
ENV_FILE="${ENV_FILE:-.env}"
if [[ -f "$ENV_FILE" ]]; then
	# Preserve caller overrides for keys backup.sh cares about.
	_bak_POSTGRES_DB="${POSTGRES_DB-}"
	_bak_POSTGRES_USER="${POSTGRES_USER-}"
	_bak_BACKUP_DIR="${BACKUP_DIR-}"
	_bak_RETENTION_DAYS="${RETENTION_DAYS-}"
	_bak_COMPOSE_FILE="${COMPOSE_FILE-}"
	set -a
	# shellcheck disable=SC1090
	source "$ENV_FILE"
	set +a
	[[ -n "${_bak_POSTGRES_DB}" ]] && POSTGRES_DB="${_bak_POSTGRES_DB}"
	[[ -n "${_bak_POSTGRES_USER}" ]] && POSTGRES_USER="${_bak_POSTGRES_USER}"
	[[ -n "${_bak_BACKUP_DIR}" ]] && BACKUP_DIR="${_bak_BACKUP_DIR}"
	[[ -n "${_bak_RETENTION_DAYS}" ]] && RETENTION_DAYS="${_bak_RETENTION_DAYS}"
	[[ -n "${_bak_COMPOSE_FILE}" ]] && COMPOSE_FILE="${_bak_COMPOSE_FILE}"
	unset _bak_POSTGRES_DB _bak_POSTGRES_USER _bak_BACKUP_DIR _bak_RETENTION_DAYS _bak_COMPOSE_FILE
fi

COMPOSE_FILE="${COMPOSE_FILE:-compose.prod.yml}"
BACKUP_DIR="${BACKUP_DIR:-./backups}"
RETENTION_DAYS="${RETENTION_DAYS:-14}"
POSTGRES_DB="${POSTGRES_DB:-verdict}"
POSTGRES_USER="${POSTGRES_USER:-postgres}"

if ! [[ "$RETENTION_DAYS" =~ ^[0-9]+$ ]]; then
	echo "backup: RETENTION_DAYS must be a non-negative integer" >&2
	exit 1
fi

mkdir -p "$BACKUP_DIR"

timestamp="$(date -u +%Y%m%dT%H%M%SZ)"
outfile="${BACKUP_DIR}/verdict-${timestamp}.sql.gz"
tmpfile="${outfile}.tmp"

cleanup_tmp() {
	rm -f "$tmpfile"
}
trap cleanup_tmp EXIT

echo "backup: writing ${outfile}"
# Preserve ownership and ACL (GRANT/REVOKE) so restores keep verdict_app /
# verdict_migrator privileges. Roles themselves are not created by pg_dump —
# pre-create them before restore (see deploy/README.md).
docker compose -f "$COMPOSE_FILE" exec -T postgres \
	pg_dump -U "$POSTGRES_USER" "$POSTGRES_DB" \
	| gzip -c >"$tmpfile"
mv "$tmpfile" "$outfile"
trap - EXIT

echo "backup: pruning backups older than ${RETENTION_DAYS} day(s) in ${BACKUP_DIR}"
find "$BACKUP_DIR" -type f -name 'verdict-*.sql.gz' -mtime "+${RETENTION_DAYS}" -print -delete || true

echo "backup: done"
