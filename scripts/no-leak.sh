#!/usr/bin/env bash
# Fails if the public repository tree contains forbidden personal, infra, or secret material.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

# Patterns intentionally conservative. Add terms carefully to avoid false positives on
# legitimate product docs (e.g. "operator", "developer", "postgres").
PATTERNS=(
  # Personal names / approval phrases (neutral roles only in this repo).
  'Denis'
  'Barzakovsky'
  'Barzakouski'
  'CTO approved'
  'CTO-approved'
  # Private infra / hosting / production indicators.
  'digitalocean'
  'DigitalOcean'
  'hetzner'
  'Hetzner'
  'linode'
  'Linode'
  'vultr'
  'Vultr'
  'fly\.io'
  'render\.com'
  'railway\.app'
  'barzoj\.nl'
  'barzoj\.com'
  # Secret-like material.
  'BEGIN RSA PRIVATE KEY'
  'BEGIN OPENSSH PRIVATE KEY'
  'BEGIN PRIVATE KEY'
  'AKIA[0-9A-Z]{16}'
  'xox[baprs]-'
  'ghp_[A-Za-z0-9]{20,}'
  'github_pat_[A-Za-z0-9_]{20,}'
)

# grep --exclude-dir matches the directory base name, not a path prefix.
EXCLUDE_DIR_NAMES=(
  .git
  gen
  node_modules
  bin
  dist
  coverage
)

EXCLUDE_ARGS=()
for d in "${EXCLUDE_DIR_NAMES[@]}"; do
  EXCLUDE_ARGS+=(--exclude-dir="$d")
done

# Files that intentionally mention leak detection terms (this script).
ALLOWLIST=(
  './scripts/no-leak.sh'
)

failed=0
for pat in "${PATTERNS[@]}"; do
  matches="$(grep -RInE "${EXCLUDE_ARGS[@]}" --exclude='*.png' --exclude='*.jpg' --exclude='*.jpeg' --exclude='*.gif' --exclude='*.webp' --exclude='*.pdf' -e "$pat" . || true)"
  if [[ -z "$matches" ]]; then
    continue
  fi
  filtered="$(printf '%s\n' "$matches" | while IFS= read -r line; do
    [[ -z "$line" ]] && continue
    file="${line%%:*}"
    allow=0
    for a in "${ALLOWLIST[@]}"; do
      if [[ "$file" == "$a" ]]; then
        allow=1
        break
      fi
    done
    if [[ $allow -eq 0 ]]; then
      printf '%s\n' "$line"
    fi
  done)"
  if [[ -n "$filtered" ]]; then
    echo "no-leak: pattern /$pat/ matched:" >&2
    printf '%s\n' "$filtered" >&2
    failed=1
  fi
done

if [[ "$failed" -ne 0 ]]; then
  echo "no-leak: failed — remove personal names, private infra, production hosts, and secrets." >&2
  exit 1
fi

echo "no-leak: ok"
