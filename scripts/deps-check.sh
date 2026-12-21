#!/usr/bin/env bash
# Fails when deps.allow and the direct dependencies in go.mod,
# tools/antislop/go.mod and api/frontends/web/package.json differ in either
# direction. A tool directive counts as a direct dependency.
set -euo pipefail
cd "$(dirname "$0")/.."

PACKAGE_JSON="${PACKAGE_JSON:-api/frontends/web/package.json}"

used="$(
  {
    for mod in go.mod tools/antislop/go.mod; do
      go mod edit -json "$mod" | jq -r '.Require[]? | select(.Indirect | not) | .Path'
      # A tool directive names a package. Its module is the longest required
      # module path that the package path starts with.
      go mod edit -json "$mod" | jq -r '
        [.Require[]?.Path] as $mods
        | .Tool[]?.Path as $tool
        | [$mods[] | . as $m | select($tool == $m or ($tool | startswith($m + "/")))] | max_by(length) // $tool'
    done
    if [ -f "$PACKAGE_JSON" ]; then
      jq -r '(.dependencies // {}), (.devDependencies // {}) | keys[]' "$PACKAGE_JSON"
    fi
  } | sort -u
)"
allowed="$(grep -vE '^[[:space:]]*(#|$)' deps.allow | awk '{print $1}' | sort -u)"

missing="$(comm -23 <(echo "$used") <(echo "$allowed"))"
unused="$(comm -13 <(echo "$used") <(echo "$allowed"))"

fail=0
if [ -n "$missing" ]; then
  echo "deps.allow has no line for these direct dependencies. Add '<module> <reason>' and an ADR:" >&2
  while read -r line; do echo "  $line"; done <<<"$missing" >&2
  fail=1
fi
if [ -n "$unused" ]; then
  echo "deps.allow lists these, but no go.mod and not $PACKAGE_JSON use them. Remove the lines:" >&2
  while read -r line; do echo "  $line"; done <<<"$unused" >&2
  fail=1
fi
exit "$fail"
