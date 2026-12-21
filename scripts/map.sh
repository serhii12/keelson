#!/usr/bin/env bash
# Prints each package's one-line doc, its exported types, and the method set of
# each exported interface: the parts of the system a human reads.
set -euo pipefail
cd "$(dirname "$0")/.."

module="$(go list -m)/"

go list -f '{{if and (ne .Name "main") .GoFiles}}{{.ImportPath}}{{"\t"}}{{.Doc}}{{end}}' ./... |
  while IFS=$'\t' read -r pkg doc; do
    [ -n "$pkg" ] || continue
    printf '%s\n  %s\n' "${pkg#"$module"}" "$doc"
    { go doc -short "$pkg" </dev/null 2>/dev/null | grep -E '^type ' || true; } | while read -r line; do
      echo "    $line"
      if [[ "$line" =~ ^type\ ([A-Za-z0-9_]+)\ interface ]]; then
        go doc "$pkg" "${BASH_REMATCH[1]}" </dev/null |
          awk '/^type .* interface \{/{on=1; next} on && /^\}/{exit} on && NF && $1 !~ /^\/\// {sub(/^[ \t]+/, ""); print "        " $0}'
      fi
    done
    echo
  done
