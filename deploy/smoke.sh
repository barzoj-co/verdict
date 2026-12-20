#!/usr/bin/env bash
# Post-deploy smoke check: GET /healthz must return HTTP 200.
set -euo pipefail

BASE_URL="${1:-${BASE_URL:-}}"
if [[ -z "$BASE_URL" ]]; then
	echo "usage: $0 <BASE_URL>" >&2
	echo "example: BASE_URL=https://api.example.com $0" >&2
	echo "     or: $0 https://api.example.com" >&2
	exit 1
fi

# Trim trailing slash.
BASE_URL="${BASE_URL%/}"
url="${BASE_URL}/healthz"

echo "smoke: GET ${url}"
# -f fails on HTTP errors; -S shows errors; -o discards body; -w prints status.
status="$(curl -fsS -o /dev/null -w '%{http_code}' --connect-timeout 10 --max-time 30 "$url")"
if [[ "$status" != "200" ]]; then
	echo "smoke: expected 200 from /healthz, got ${status}" >&2
	exit 1
fi

echo "smoke: ok (200)"
