#!/usr/bin/env bash
# Fails when the first page load ships more than the budget, gzip-compressed.
# "Initial" means what index.html loads before any route code: its entry
# scripts, modulepreloads and stylesheets. Lazy route chunks are not counted.
#
#   scripts/budget.sh          check, print sizes, exit 1 when over budget
#   scripts/budget.sh --json   print {"initial_js":N,"all_js":N,"css":N} in bytes
set -euo pipefail

DIST="${DIST:-api/frontends/web/dist}"
JS_BUDGET="${JS_BUDGET:-150000}"
CSS_BUDGET="${CSS_BUDGET:-20000}"

index="$DIST/index.html"
[ -f "$index" ] || { echo "budget: $index not found; build the web app first" >&2; exit 1; }

gz() { gzip -9 -c "$1" | wc -c; }

refs() {
  grep -oE "<(script|link)[^>]*>" "$index" | grep -E "$1" |
    grep -oE '(src|href)="[^"]+"' | sed -E 's/^(src|href)="(\.?\/)?(.*)"$/\3/' | grep -v '://' | sort -u
}

initial_js=0
while read -r f; do
  [ -n "$f" ] && initial_js=$((initial_js + $(gz "$DIST/$f")))
done < <(refs 'type="module"|rel="modulepreload"' | grep -E '\.m?js$' || true)

css=0
while read -r f; do
  [ -n "$f" ] && css=$((css + $(gz "$DIST/$f")))
done < <(refs 'rel="stylesheet"' | grep -E '\.css$' || true)

all_js=0
while IFS= read -r -d '' f; do
  all_js=$((all_js + $(gz "$f")))
done < <(find "$DIST" -type f \( -name '*.js' -o -name '*.mjs' \) -print0)

if [ "${1:-}" = "--json" ]; then
  printf '{"initial_js":%d,"all_js":%d,"css":%d}\n' "$initial_js" "$all_js" "$css"
  exit 0
fi

printf 'initial JS %d / %d bytes gzip\nCSS        %d / %d bytes gzip\nall JS     %d bytes gzip\n' \
  "$initial_js" "$JS_BUDGET" "$css" "$CSS_BUDGET" "$all_js"

fail=0
[ "$initial_js" -le "$JS_BUDGET" ] || { echo "budget: initial JS is over budget" >&2; fail=1; }
[ "$css" -le "$CSS_BUDGET" ] || { echo "budget: CSS is over budget" >&2; fail=1; }
exit "$fail"
