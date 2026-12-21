#!/usr/bin/env bash
# The CI checks that need git history or an optional tool. Each one runs
# when it can and says so when it cannot, so make check stays honest.
#   oasdiff breaking: api/openapi.json against the main branch, when main
#   has the file. On main itself it compares with the last commit.
#   gitleaks: the history and the tracked tree, when gitleaks is installed.
set -euo pipefail
cd "$(dirname "$0")/.."

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

if git rev-parse -q --verify main >/dev/null && git cat-file -e main:api/openapi.json 2>/dev/null; then
  git show main:api/openapi.json >"$tmp/base.json"
  go tool oasdiff breaking "$tmp/base.json" api/openapi.json --fail-on ERR --allow-external-refs=false
  echo "oasdiff: no breaking change against main"
else
  echo "oasdiff: skipped, no main branch with api/openapi.json"
fi

if command -v gitleaks >/dev/null; then
  gitleaks git --redact --no-banner .
  # The tracked and new files only, as CI sees them: node_modules and build
  # output are not part of the change.
  git ls-files -z --cached --others --exclude-standard | xargs -0 -I{} cp --parents {} "$tmp/" 2>/dev/null || true
  gitleaks dir --redact --no-banner --config .gitleaks.toml "$tmp"
else
  echo "gitleaks: skipped, not installed. CI scans the history and the tree."
fi
