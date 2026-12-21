#!/usr/bin/env bash
# Usage: scripts/parallel.sh 'COMMAND' ['COMMAND' ...]
#
# Runs each command at the same time, then prints each command's output in
# the given order, with its time and result. It exits 1 when any command
# failed, after all of them finish, so one failure never hides another.
set -uo pipefail

[ $# -gt 0 ] || { echo "usage: scripts/parallel.sh 'COMMAND' ..." >&2; exit 2; }

dir="$(mktemp -d)"
trap 'rm -rf "$dir"' EXIT

pids=()
for i in $(seq 0 $(($# - 1))); do
  cmd="${*:$((i + 1)):1}"
  (
    start=$SECONDS
    bash -eu -o pipefail -c "$cmd" >"$dir/$i.out" 2>&1
    status=$?
    echo "$status $((SECONDS - start))" >"$dir/$i.status"
  ) &
  pids+=("$!")
done

failed=0
for i in $(seq 0 $(($# - 1))); do
  wait "${pids[$i]}"
  cmd="${*:$((i + 1)):1}"
  read -r status secs <"$dir/$i.status"
  if [ "$status" -eq 0 ]; then
    echo "== ok   (${secs}s) $cmd"
  else
    echo "== FAIL (${secs}s, exit $status) $cmd"
    failed=1
  fi
  cat "$dir/$i.out"
done
exit "$failed"
