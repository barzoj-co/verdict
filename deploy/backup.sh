#!/usr/bin/env bash
# Dump the Compose Postgres database to a gzipped SQL file and prune old backups.
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$SCRIPT_DIR"

# Load one key from a Compose-style .env without bash `source`.
# Compose files are not shell scripts: `$`, spaces, and `$$` must not be expanded
# or executed here. Explicit non-empty environment values win over the file.
load_compose_env_key() {
	local want="$1"
	local file="$2"
	local line key raw value found=0
	if [[ -n "${!want-}" ]]; then
		return 0
	fi
	while IFS= read -r line || [[ -n "$line" ]]; do
		line="${line%$'\r'}"
		line="${line#"${line%%[![:space:]]*}"}"
		[[ -z "$line" || "$line" == \#* ]] && continue
		if [[ "$line" == export[[:space:]]* ]]; then
			line="${line#export}"
			line="${line#"${line%%[![:space:]]*}"}"
		fi
		[[ "$line" == *=* ]] || continue
		key="${line%%=*}"
		raw="${line#*=}"
		key="${key%"${key##*[![:space:]]}"}"
		[[ "$key" == "$want" ]] || continue
		# Optional trailing ` # comment` after the closing quote; `#` inside quotes stays.
		if [[ "$raw" =~ ^\"(.*)\"([[:space:]]+#.*)?[[:space:]]*$ ]]; then
			value="${BASH_REMATCH[1]}"
		elif [[ "$raw" =~ ^\'(.*)\'([[:space:]]+#.*)?[[:space:]]*$ ]]; then
			value="${BASH_REMATCH[1]}"
		else
			value="${raw#"${raw%%[![:space:]]*}"}"
			value="${value%"${value##*[![:space:]]}"}"
			# Unquoted Compose values may carry a trailing ` # comment`.
			if [[ "$value" == *[[:space:]]#* ]]; then
				value="${value%%[[:space:]]#*}"
				value="${value%"${value##*[![:space:]]}"}"
			fi
		fi
		# Compose escapes a literal `$` as `$$`.
		value="${value//\$\$/\$}"
		# Last matching key wins (Docker Compose .env semantics).
		found=1
	done <"$file"
	if ((found)); then
		printf -v "$want" '%s' "$value"
	fi
}

backup_main() {
	# Parse only the keys backup.sh needs. COMPOSE_FILE stays env/default only.
	ENV_FILE="${ENV_FILE:-.env}"
	if [[ -f "$ENV_FILE" ]]; then
		load_compose_env_key POSTGRES_DB "$ENV_FILE"
		load_compose_env_key POSTGRES_USER "$ENV_FILE"
		load_compose_env_key BACKUP_DIR "$ENV_FILE"
		load_compose_env_key RETENTION_DAYS "$ENV_FILE"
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

	local timestamp outfile tmpfile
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
}

if [[ "${BASH_SOURCE[0]}" == "$0" ]]; then
	backup_main "$@"
fi
