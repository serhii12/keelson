#!/usr/bin/env bash
# Usage: scripts/affected-go-packages.sh BASE_REF
#        scripts/affected-go-packages.sh --files < changed-paths.txt
#        scripts/affected-go-packages.sh --self-test
#
# Prints the Go packages whose tests a change can affect: each package that
# holds a changed file, and each package whose code or tests import one of
# them, directly or not. Prints "./..." for the whole suite when it cannot
# tell: a changed file outside every Go package (docs, scripts, CI, go.mod),
# a deleted package, or any error. It fails closed: when in doubt, all tests.
#
# A file without .go in a folder without Go files counts for the nearest
# parent folder with Go files, because that package may embed it.
#
# A selection always holds api/services/app/tests: its nolint guard reads every
# Go file in the repo, which the import graph does not show.
set -euo pipefail
cd "$(dirname "$0")/.."

module="$(go list -m)"

all() { echo "./..."; exit 0; }

select_for() {
  local changed=() f dir
  while IFS= read -r f; do
    [ -n "$f" ] || continue
    case "$f" in
      go.mod | go.sum | go.work | go.work.sum) all ;;
    esac
    dir="$(dirname "$f")"
    while [ "$dir" != "." ] && ! compgen -G "$dir/*.go" >/dev/null; do
      dir="$(dirname "$dir")"
    done
    # No Go package holds this file: docs, scripts, CI and the like.
    [ "$dir" != "." ] || all
    changed+=("$module/$dir")
  done
  [ "${#changed[@]}" -gt 0 ] || all

  # Every package, test variants included, with all that it imports.
  go list -test -deps=false -f '{{.ImportPath}} {{join .Deps " "}}' ./... |
    awk -v guard="$module/api/services/app/tests" -v want="$(printf '%s\n' "${changed[@]}" | sort -u | tr '\n' ' ')" '
      BEGIN { n = split(want, w, " "); for (i = 1; i <= n; i++) if (w[i] != "") c[w[i]] = 1 }
      {
        pkg = $1
        sub(/ \[.*$/, "", pkg); sub(/\.test$/, "", pkg); sub(/_test$/, "", pkg)
        hit = (pkg in c)
        for (i = 2; i <= NF && !hit; i++) if ($i in c) hit = 1
        if (hit) { print pkg; any = 1 }
      }
      END { if (any) print guard }' | sort -u
}

self_test() {
  local out
  expect() { # expect NAME PATH WANT
    out="$(printf '%s\n' "$2" | select_for)"
    if ! grep -qxF "$3" <<<"$out"; then
      echo "self-test FAIL: $1: a change to $2 did not select $3" >&2
      echo "$out" >&2
      exit 1
    fi
    echo "self-test ok: $1"
  }
  # A change to a low layer must reach the end-to-end tests that use it.
  expect "foundation reaches the app tests" foundation/web/request.go "$module/api/services/app/tests"
  # A migration is embedded by its package, so its tests and users run.
  expect "embedded SQL reaches its package" "$(git ls-files 'business/sdk/migrate/sql/*.sql' | head -1)" "$module/business/sdk/migrate"
  expect "embedded SQL reaches the app tests" "$(git ls-files 'business/sdk/migrate/sql/*.sql' | head -1)" "$module/api/services/app/tests"
  # The nolint guard reads every Go file, also where no app test imports it.
  expect "every Go change reaches the nolint guard" api/tooling/fakeidp/main.go "$module/api/services/app/tests"
  # Files outside every package run the whole suite.
  expect "docs run all" docs/testing.md "./..."
  expect "go.mod runs all" go.mod "./..."
  expect "CI runs all" .github/workflows/ci.yml "./..."
}

case "${1:-}" in
  --self-test) self_test ;;
  --files) out="$(select_for)" || all; [ -n "$out" ] || all; echo "$out" ;;
  "" | -*) echo "usage: affected-go-packages.sh BASE_REF | --files | --self-test" >&2; exit 2 ;;
  *)
    base="$1"
    files="$(git diff --name-only --no-renames "$base...HEAD")" || all
    out="$(printf '%s\n' "$files" | select_for)" || all
    [ -n "$out" ] || all
    echo "$out"
    ;;
esac
