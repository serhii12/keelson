#!/usr/bin/env bash
# Fails when a tracked or new file holds a string with a known secret key
# prefix. It is a fast check for every commit; gitleaks in CI is the deep scan.
# A line that holds a fake key on purpose ends with: secret-scan:allow
set -euo pipefail
cd "$(dirname "$0")/.."

pattern='(\bsk-(proj-|ant-)?[A-Za-z0-9_-]{20,}|\bsk_live_[A-Za-z0-9]{20,}|\bghp_[A-Za-z0-9]{36}|\bgithub_pat_[A-Za-z0-9_]{22,}|\bxox[abprs]-[A-Za-z0-9-]{10,}|\bAKIA[0-9A-Z]{16}\b|\bsntrys_[A-Za-z0-9]{20,}|-----BEGIN ([A-Z]+ )?PRIVATE KEY-----)'

if git rev-parse --is-inside-work-tree >/dev/null 2>&1; then
  list() { git ls-files -z --cached --others --exclude-standard; }
else
  list() { find . -type f -not -path './.git/*' -not -path '*/node_modules/*' -not -path '*/dist/*' -print0; }
fi

hits="$(list | xargs -0 grep -IEn "$pattern" -- 2>/dev/null | grep -v 'secret-scan:allow' || true)"
if [ -n "$hits" ]; then
  echo "secret-scan: these lines look like real keys. Remove them and rotate the keys:" >&2
  echo "$hits" | sed -E 's/^([^:]+:[0-9]+):.*/  \1/' >&2
  exit 1
fi
echo "secret-scan: no known key prefixes found."
