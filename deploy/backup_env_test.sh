#!/usr/bin/env bash
# Unit checks for Compose .env parsing used by backup.sh (no docker required).
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=backup.sh
# shellcheck disable=SC1091
source "$SCRIPT_DIR/backup.sh"

fail() {
	echo "backup_env_test: FAIL: $*" >&2
	exit 1
}

assert_eq() {
	local got="$1" want="$2" label="$3"
	[[ "$got" == "$want" ]] || fail "$label: got $(printf %q "$got") want $(printf %q "$want")"
}

tmpdir="$(mktemp -d)"
trap 'rm -rf "$tmpdir"' EXIT

cat >"$tmpdir/env" <<'EOF'
# comment
export POSTGRES_DB=from_file
POSTGRES_USER="user with spaces"
BACKUP_DIR='./back ups'
RETENTION_DAYS=7 # days
IGNORED_KEY=nope
COMPOSE_FILE=should_not_load.yml
POSTGRES_PASSWORD=secret$$not_read
EOF

unset POSTGRES_DB POSTGRES_USER BACKUP_DIR RETENTION_DAYS COMPOSE_FILE || true
load_compose_env_key POSTGRES_DB "$tmpdir/env"
load_compose_env_key POSTGRES_USER "$tmpdir/env"
load_compose_env_key BACKUP_DIR "$tmpdir/env"
load_compose_env_key RETENTION_DAYS "$tmpdir/env"
assert_eq "${POSTGRES_DB}" 'from_file' 'file POSTGRES_DB'
assert_eq "${POSTGRES_USER}" 'user with spaces' 'file POSTGRES_USER'
assert_eq "${BACKUP_DIR}" './back ups' 'file BACKUP_DIR'
assert_eq "${RETENTION_DAYS}" '7' 'file RETENTION_DAYS strips comment'
# backup_main only loads the four keys above; COMPOSE_FILE stays unset here.
assert_eq "${COMPOSE_FILE-}" '' 'COMPOSE_FILE not loaded by backup key set'

# Explicit non-empty overrides win; $$ unescapes; no shell execution.
cat >"$tmpdir/env2" <<'EOF'
POSTGRES_DB=`echo pwned`
POSTGRES_USER=$(echo pwned)
BACKUP_DIR=pass$$word
RETENTION_DAYS=3
EOF
POSTGRES_DB='override_db'
unset POSTGRES_USER BACKUP_DIR RETENTION_DAYS || true
load_compose_env_key POSTGRES_DB "$tmpdir/env2"
load_compose_env_key POSTGRES_USER "$tmpdir/env2"
load_compose_env_key BACKUP_DIR "$tmpdir/env2"
load_compose_env_key RETENTION_DAYS "$tmpdir/env2"
assert_eq "${POSTGRES_DB}" 'override_db' 'override POSTGRES_DB'
unset POSTGRES_DB
load_compose_env_key POSTGRES_DB "$tmpdir/env2"
# shellcheck disable=SC2016
assert_eq "${POSTGRES_DB}" '`echo pwned`' 'no backtick exec'
POSTGRES_DB='override_db'
# shellcheck disable=SC2016
assert_eq "${POSTGRES_USER}" '$(echo pwned)' 'no command subst'
# shellcheck disable=SC2016
assert_eq "${BACKUP_DIR}" 'pass$word' 'dollar escape'
assert_eq "${RETENTION_DAYS}" '3' 'RETENTION_DAYS'

# Quoted values with trailing `# comment`; `#` inside quotes must stay intact.
cat >"$tmpdir/env3" <<'EOF'
RETENTION_DAYS="14" # weeks
POSTGRES_USER='foo#bar' # comment
BACKUP_DIR="path#with#hash" # note
POSTGRES_DB='db_name' # trailing
EOF
unset POSTGRES_DB POSTGRES_USER BACKUP_DIR RETENTION_DAYS || true
load_compose_env_key RETENTION_DAYS "$tmpdir/env3"
load_compose_env_key POSTGRES_USER "$tmpdir/env3"
load_compose_env_key BACKUP_DIR "$tmpdir/env3"
load_compose_env_key POSTGRES_DB "$tmpdir/env3"
assert_eq "${RETENTION_DAYS}" '14' 'double-quoted RETENTION_DAYS strips trailing comment'
assert_eq "${POSTGRES_USER}" 'foo#bar' 'single-quoted value keeps # inside quotes'
assert_eq "${BACKUP_DIR}" 'path#with#hash' 'double-quoted value keeps # inside quotes'
assert_eq "${POSTGRES_DB}" 'db_name' 'single-quoted POSTGRES_DB strips trailing comment'

# Duplicate keys: last definition wins (Compose .env semantics).
cat >"$tmpdir/env4" <<'EOF'
RETENTION_DAYS=7
RETENTION_DAYS=21
POSTGRES_DB=first
POSTGRES_DB=second
EOF
unset POSTGRES_DB RETENTION_DAYS || true
load_compose_env_key RETENTION_DAYS "$tmpdir/env4"
load_compose_env_key POSTGRES_DB "$tmpdir/env4"
assert_eq "${RETENTION_DAYS}" '21' 'duplicate RETENTION_DAYS last-wins'
assert_eq "${POSTGRES_DB}" 'second' 'duplicate POSTGRES_DB last-wins'

echo "backup_env_test: ok"
