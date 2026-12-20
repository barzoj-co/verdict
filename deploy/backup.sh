#!/usr/bin/env bash
# Dump the Compose Postgres database to a gzipped SQL file and prune old backups.
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$SCRIPT_DIR"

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

echo "backup: writing ${outfile}"
docker compose -f "$COMPOSE_FILE" exec -T postgres \
	pg_dump -U "$POSTGRES_USER" --no-owner --no-acl "$POSTGRES_DB" \
	| gzip -c >"$outfile"

echo "backup: pruning backups older than ${RETENTION_DAYS} day(s) in ${BACKUP_DIR}"
find "$BACKUP_DIR" -type f -name 'verdict-*.sql.gz' -mtime "+${RETENTION_DAYS}" -print -delete || true

echo "backup: done"
