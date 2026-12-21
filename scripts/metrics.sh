#!/usr/bin/env bash
# Prints one JSON line (schema 1) describing this commit. CI uploads it as the
# metrics artifact, and /retro reads the artifacts of the runs on main.
# Timings come from the environment: METRIC_<NAME>_MS=<int> becomes timings_ms.<name>.
# BINARY (default bin/app) and api/frontends/web/dist are measured only when they exist.
set -euo pipefail
cd "$(dirname "$0")/.."

BINARY="${BINARY:-bin/app}"

num_or_null() { [ -n "${1:-}" ] && echo "$1" || echo null; }

commit="$(git rev-parse --verify -q HEAD || echo unknown)"
go_version="$(go env GOVERSION)"
node_version="$(node --version 2>/dev/null || true)"

timings="$(env | sed -nE 's/^METRIC_([A-Z0-9_]+)_MS=([0-9]+)$/\1 \2/p' |
  jq -Rn '[inputs | split(" ") | {key: (.[0] | ascii_downcase), value: (.[1] | tonumber)}] | from_entries')"

go_deps="$(go mod edit -json | jq -c '{direct: ([.Require[]? | select(.Indirect | not)] | length), indirect: ([.Require[]? | select(.Indirect)] | length)}')"

npm_direct=""
npm_total=""
if [ -f api/frontends/web/package.json ]; then
  npm_direct="$(jq '[(.dependencies // {}), (.devDependencies // {})] | add | length' api/frontends/web/package.json)"
fi
if [ -f api/frontends/web/pnpm-lock.yaml ]; then
  npm_total="$(awk '/^packages:/{on=1; next} /^[^ ]/{on=0} on && /^  [^ ].*:$/{n++} END{print n+0}' api/frontends/web/pnpm-lock.yaml)"
fi

generated() { grep -qiE 'code generated|do not edit|auto-?generated' < <(head -n 5 "$1"); }

count_loc() {
  local total=0 f
  while IFS= read -r -d '' f; do
    generated "$f" && continue
    total=$((total + $(grep -cv '^[[:space:]]*$' "$f" || true)))
  done
  echo "$total"
}

go_loc="$(git ls-files -z --cached --others --exclude-standard -- '*.go' ':!:*_test.go' 2>/dev/null | count_loc)"
go_test_loc="$(git ls-files -z --cached --others --exclude-standard -- '*_test.go' 2>/dev/null | count_loc)"
ts_loc="$(git ls-files -z --cached --others --exclude-standard -- 'api/frontends/web/src/*.ts' 'api/frontends/web/src/*.tsx' ':!:*.gen.ts' ':!:*.d.ts' 2>/dev/null | count_loc)"

binary_bytes=""
[ -f "$BINARY" ] && binary_bytes="$(wc -c <"$BINARY" | tr -d ' ')"

bundle=null
[ -f api/frontends/web/dist/index.html ] && bundle="$(scripts/budget.sh --json)"

jq -cn \
  --arg ts "$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
  --arg commit "$commit" \
  --arg go "$go_version" \
  --arg node "$node_version" \
  --argjson timings "$timings" \
  --argjson go_deps "$go_deps" \
  --argjson npm_direct "$(num_or_null "$npm_direct")" \
  --argjson npm_total "$(num_or_null "$npm_total")" \
  --argjson go_loc "$go_loc" \
  --argjson go_test_loc "$go_test_loc" \
  --argjson ts_loc "$ts_loc" \
  --argjson binary_bytes "$(num_or_null "$binary_bytes")" \
  --argjson bundle "$bundle" \
  '{
    schema: 1,
    ts: $ts,
    commit: $commit,
    go: $go,
    node: (if $node == "" then null else $node end),
    timings_ms: $timings,
    deps: {go_direct: $go_deps.direct, go_indirect: $go_deps.indirect, npm_direct: $npm_direct, npm_total: $npm_total},
    loc: {go: $go_loc, go_test: $go_test_loc, ts: $ts_loc},
    binary_bytes: $binary_bytes,
    bundle_gzip_bytes: $bundle
  }'
