#!/usr/bin/env bash
# Usage: scripts/ci-stage-limits.sh JOBS_JSON [LIMITS_JSON]
#
# Reads the jobs of one CI run (the GitHub API "list jobs for a workflow run
# attempt" answer), sorts each step into a stage and sums its seconds per
# job. Prints every job's stage times, and a warning for each stage over its
# limit in .github/ci-stage-limits.json. Over a limit never fails: runner speed
# and queue time change with GitHub's load, not with the code. Queue is the
# wait from job creation to start. A step that fits no stage counts as "other"
# and has no limit.
set -euo pipefail
jobs="${1:?usage: ci-stage-limits.sh JOBS_JSON [LIMITS_JSON]}"
limits="${2:-$(dirname "$0")/../.github/ci-stage-limits.json}"
out="$(mktemp)"
trap 'rm -f "$out"' EXIT

jq -r --slurpfile lim "$limits" '
  def secs($a; $b): (($b | fromdate) - ($a | fromdate));
  def stage:
    if test("^(Set up job|Initialize containers|Run actions/(checkout|setup-go|setup-node|cache|download-artifact)|Run pnpm/action-setup|Run ruby/setup-ruby|Install |Run pnpm .*install|Run go install|Run scripts/install-|Run make setup)") then "setup"
    elif test("make check") then "check"
    elif test("golangci-lint|antislop|go vet|vp check|oxlint|react-doctor|govulncheck|deps-check|secret-scan|gitleaks|Scan the history") then "lint"
    elif test("tsc") then "typecheck"
    elif test("go build|docker build|pnpm .*build|Build ") then "build"
    elif test("go test|vp test|e2e|Smoke-test|start=") then "tests"
    else "other" end;
  [ .jobs[]
    | select(.status == "completed" and .conclusion != "skipped" and .name != "ci-ok")
    | . as $j
    | ([{stage: "queue", s: secs($j.created_at; $j.started_at)}]
       + [ .steps[] | select(.started_at and .completed_at)
           | {stage: (.name | stage), s: secs(.started_at; .completed_at)} ])
    | group_by(.stage)[]
    | {job: $j.name, stage: .[0].stage, s: (map(.s) | add), limit: ($lim[0][.[0].stage] // null)}
  ] as $rows
  | $rows[] | "\(.job)\t\(.stage)\t\(.s)s\t" + (if .limit == null then "-" else "limit \(.limit)s" end) + (if .limit != null and .s > .limit then "\tOVER" else "" end)
' "$jobs" > "$out"
cat "$out"
# On stderr, so a caller can format the table on stdout.
awk -F'\t' '$5 == "OVER" { print "::warning title=Slow CI stage::" $1 " " $2 " took " $3 ", " $4 }' "$out" >&2
