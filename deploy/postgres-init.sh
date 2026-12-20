#!/bin/sh
# First-boot Postgres init (docker-entrypoint-initdb.d).
# Creates verdict_migrator / verdict_app from env passwords and installs pg_trgm.
# Passwords are set only when roles are created; later boots skip this script.
set -eu

: "${POSTGRES_USER:?POSTGRES_USER is required}"
: "${POSTGRES_DB:?POSTGRES_DB is required}"
: "${VERDICT_APP_PASSWORD:?VERDICT_APP_PASSWORD is required}"
: "${VERDICT_MIGRATOR_PASSWORD:?VERDICT_MIGRATOR_PASSWORD is required}"

psql -v ON_ERROR_STOP=1 \
	--username "$POSTGRES_USER" \
	--dbname "$POSTGRES_DB" <<EOSQL
CREATE EXTENSION IF NOT EXISTS pg_trgm;
EOSQL

create_role_if_missing() {
	role_name="$1"
	role_password="$2"
	exists="$(psql -tAc --username "$POSTGRES_USER" --dbname "$POSTGRES_DB" \
		"SELECT 1 FROM pg_roles WHERE rolname = '${role_name}'")"
	if [ "$exists" = "1" ]; then
		return 0
	fi
	# :'pw' is psql client quoting — safe for most password characters.
	psql -v ON_ERROR_STOP=1 \
		--username "$POSTGRES_USER" \
		--dbname "$POSTGRES_DB" \
		-v pw="$role_password" <<EOSQL
CREATE ROLE ${role_name} LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT PASSWORD :'pw';
EOSQL
}

create_role_if_missing verdict_migrator "$VERDICT_MIGRATOR_PASSWORD"
create_role_if_missing verdict_app "$VERDICT_APP_PASSWORD"

psql -v ON_ERROR_STOP=1 \
	--username "$POSTGRES_USER" \
	--dbname "$POSTGRES_DB" \
	-v dbname="$POSTGRES_DB" <<'EOSQL'
GRANT CONNECT ON DATABASE :"dbname" TO verdict_migrator;
GRANT CONNECT ON DATABASE :"dbname" TO verdict_app;
GRANT CREATE, USAGE ON SCHEMA public TO verdict_migrator;
GRANT USAGE ON SCHEMA public TO verdict_app;
EOSQL
