#!/usr/bin/env bash
# Turns this repo into a backend-only service: it deletes the React app and
# everything that only serves it, and leaves a repo that passes make check.
# Run it on a clean tree so that git shows the change.
#
#   scripts/strip-frontend.sh            strip the web app
#   scripts/strip-frontend.sh --dry-run  list what would change, change nothing
#
# Files mark web-only text with a web:start and web:end line pair, or with
# "# web" or "<!-- web -->" at the end of one line.
set -euo pipefail
cd "$(dirname "$0")/.."

dry=false
case "${1:-}" in
  "") ;;
  --dry-run) dry=true ;;
  *)
    echo "usage: scripts/strip-frontend.sh [--dry-run]" >&2
    exit 2
    ;;
esac

WEB=api/frontends/web
if [ ! -d "$WEB" ]; then
  echo "strip-frontend: $WEB does not exist; the repo is already backend only."
  exit 0
fi

delete=("$WEB" docs/rules/frontend.md scripts/budget.sh)
marked=(Dockerfile Makefile .github/workflows/ci.yml .github/dependabot.yml README.md AGENTS.md docs/rules/workflow.md docs/rules/layers.md)
# Lines that name a deleted path go too.
naming=(llms.txt .dockerignore .gitignore)
mapfile -t npm_deps < <(jq -r '(.dependencies // {}), (.devDependencies // {}) | keys[]' "$WEB/package.json")

if $dry; then
  echo "Would delete:"
  printf '  %s\n' "${delete[@]}"
  echo "Would remove web-only lines from:"
  printf '  %s\n' "${marked[@]}" "${naming[@]}"
  echo "Would replace api/services/app/web.go with a nil web app."
  echo "Would remove these deps.allow lines: ${npm_deps[*]}"
  echo "Would remove the vendored oxlint works from NOTICE."
  exit 0
fi

strip_marked() {
  local f="$1" tmp
  tmp="$(mktemp)"
  awk '
    /web:start/ { skip = 1; next }
    /web:end/ { skip = 0; next }
    skip { next }
    /[[:space:]]# web$/ || /<!-- web -->[[:space:]]*$/ { next }
    /^[[:space:]]*$/ && blank { next }
    { blank = ($0 ~ /^[[:space:]]*$/); print }
  ' "$f" >"$tmp"
  cat "$tmp" >"$f"
  rm -f "$tmp"
}

strip_naming() {
  local f="$1" tmp
  tmp="$(mktemp)"
  grep -vE 'api/frontends/web|docs/rules/frontend\.md|scripts/budget\.sh' "$f" >"$tmp" || true
  cat "$tmp" >"$f"
  rm -f "$tmp"
}

for f in "${marked[@]}"; do
  [ -f "$f" ] && strip_marked "$f"
done
for f in "${naming[@]}"; do
  [ -f "$f" ] && strip_naming "$f"
done

tmp="$(mktemp)"
awk 'NR == FNR { drop[$1] = 1; next } !($1 in drop)' <(printf '%s\n' "${npm_deps[@]}") deps.allow >"$tmp"
cat "$tmp" >deps.allow
# The two vendored oxlint works leave with the web app; NOTICE lists them last.
awk '/^anti-slop oxlint rules/ { exit } { print }' NOTICE >"$tmp"
cat "$tmp" >NOTICE
rm -f "$tmp"

cat >api/services/app/web.go <<'EOF'
package main

import "io/fs"

// webDist is nil: this service has no web app, so every unknown path gets
// the 404 problem.
var webDist fs.FS
EOF

rm -rf "${delete[@]}"
rmdir "$(dirname "$WEB")" 2>/dev/null || true

go build ./...
echo "strip-frontend: removed the web app. Run make check next."
