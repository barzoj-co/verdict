#!/usr/bin/env bash
# Non-fatal CI helper: POST e2e-junit.xml to Verdict project ingest.
# Never prints tokens or the API base URL.
# Writes VERDICT_INGEST_OUT only on HTTP 2xx so callers can gate PR summaries.
set -euo pipefail

XML_PATH="${1:-e2e-junit.xml}"

if [[ -z "${VERDICT_API_URL:-}" || -z "${VERDICT_CI_TOKEN:-}" || -z "${VERDICT_PROJECT_ID:-}" ]]; then
  echo "verdict ingest: skipped (VERDICT_API_URL / VERDICT_CI_TOKEN / VERDICT_PROJECT_ID not set)"
  exit 0
fi

if [[ ! -f "$XML_PATH" ]]; then
  echo "verdict ingest: skipped (missing $XML_PATH)"
  exit 0
fi

PROJECT_KEY="${VERDICT_PROJECT_KEY:-TMS}"
BRANCH="${VERDICT_BRANCH:-}"
COMMIT_SHA="${VERDICT_COMMIT_SHA:-}"
PIPELINE_URL="${VERDICT_PIPELINE_URL:-}"
RUN_NAME="${VERDICT_RUN_NAME:-ci-e2e}"

# Strip trailing slash from base; never echo it.
BASE="${VERDICT_API_URL%/}"
URL="${BASE}/v1/projects/${PROJECT_KEY}/ingests?non_fatal=true"

TMP_BODY="$(mktemp)"
TMP_RESP="$(mktemp)"
cleanup() { rm -f "$TMP_BODY" "$TMP_RESP"; }
trap cleanup EXIT

# Build JSON body without embedding secrets; use a file to avoid ARG_MAX.
python3 - "$XML_PATH" "$RUN_NAME" "$BRANCH" "$COMMIT_SHA" "$PIPELINE_URL" "$TMP_BODY" <<'PY'
import json, sys
xml_path, name, branch, commit, pipeline, out_path = sys.argv[1:7]
with open(xml_path, "r", encoding="utf-8") as f:
    xml = f.read()
body = {
    "format": "junit",
    "xml": xml,
    "key_rule": "name",
    "finish": True,
    "name": name or "ci-e2e",
}
if branch:
    body["branch"] = branch
if commit:
    body["commit_sha"] = commit
if pipeline:
    body["pipeline_url"] = pipeline
with open(out_path, "w", encoding="utf-8") as out:
    json.dump(body, out, ensure_ascii=False)
PY

# Never print curl transport errors (they include the target host/URL).
set +e
HTTP_CODE="$(
  curl -sS -o "$TMP_RESP" -w "%{http_code}" \
    -X POST \
    -H "Authorization: Bearer ${VERDICT_CI_TOKEN}" \
    -H "Content-Type: application/json" \
    -H "Accept: application/json" \
    --data-binary @"$TMP_BODY" \
    "$URL" 2>/dev/null
)"
CURL_EXIT=$?
set -e

if [[ "$CURL_EXIT" -ne 0 ]]; then
  echo "verdict ingest: transport error (curl exit=${CURL_EXIT})"
  exit 0
fi

INGEST_OUT="${VERDICT_INGEST_OUT:-verdict-ingest.json}"

python3 - "$HTTP_CODE" "$TMP_RESP" "$INGEST_OUT" <<'PY'
import json, sys, os
code = sys.argv[1]
path = sys.argv[2]
out_path = sys.argv[3]
try:
    with open(path, "r", encoding="utf-8") as f:
        raw = f.read().strip()
except OSError:
    raw = ""
matched = unmapped = unchanged = warnings = errors = 0
finished = False
run_id = ""
data = {}
try:
    data = json.loads(raw) if raw else {}
    matched = int(data.get("matched_count") or 0)
    unmapped = int(data.get("unmapped_count") or 0)
    unchanged = int(data.get("unchanged_count") or 0)
    warnings = len(data.get("warnings") or [])
    errors = len(data.get("errors") or [])
    finished = bool(data.get("finished"))
    if data.get("run_id") is not None:
        run_id = str(data.get("run_id"))
except Exception:
    data = {}

ok = False
try:
    status = int(code)
    ok = 200 <= status < 300
except Exception:
    ok = False

print(
    f"verdict ingest: http={code} matched={matched} unmapped={unmapped} "
    f"unchanged={unchanged} warnings={warnings} errors={errors} finished={str(finished).lower()}"
)

# Only persist a URL-free summary on HTTP 2xx so CI does not post an empty Run ID.
if not ok:
    try:
        os.remove(out_path)
    except OSError:
        pass
    sys.exit(0)

summary = {
    "run_id": run_id or None,
    "matched_count": matched,
    "unmapped_count": unmapped,
    "unchanged_count": unchanged,
    "finished": finished,
    "http_status": int(code) if str(code).isdigit() else code,
}
if isinstance(data.get("warnings"), list):
    summary["warning_count"] = len(data["warnings"])
if isinstance(data.get("errors"), list):
    summary["error_count"] = len(data["errors"])
try:
    with open(out_path, "w", encoding="utf-8") as out:
        json.dump(summary, out, ensure_ascii=False)
except OSError:
    pass
PY

# Non-fatal by contract: always exit 0 (caller also sets continue-on-error).
exit 0
