---
name: retro
description: Retro on the last two weeks. Asks how each repeated prompt could have been avoided and what the agent would complain about, finds the stack choices that made the slowest work slow, ranks what to remove, and writes each lesson back to AGENTS.md or docs/. Use when asked for /retro, or every two weeks. Writes no product code.
---

# Retro

Do not write or change product code. Do not edit ADRs. This skill writes a report and the lessons, and nothing else.

## Inputs

1. Read `docs/adr/` to learn the current stack choices.
2. Download the metrics of the last 2 weeks. Each `ci` run uploads one `metrics` artifact with one JSON line from `scripts/metrics.sh`. GitHub keeps it for 90 days.

   ```sh
   dir="$(mktemp -d)"
   since="$(date -u -v-14d +%F 2>/dev/null || date -u -d '14 days ago' +%F)"
   gh run list --workflow ci --branch main --event push --created ">=$since" \
     --json databaseId --jq '.[].databaseId' |
     while read -r id; do gh run download "$id" -n metrics -D "$dir/$id" || true; done
   cat "$dir"/*/metrics.jsonl | jq -s 'sort_by(.ts)' >"$dir/history.json"
   ```

3. Run `git log --since="2 weeks ago" --stat --format='%H %ad %s' --date=iso`.
4. If PR data is available, list the PRs merged in the last 2 weeks with their open time and number of commits.

## Steps

1. Find the 3 tasks from the last 2 weeks that took the most time or the most turns. Use PR open time, commits per task, files touched and fix-up commits as signals.
2. For each task, name the stack choice that made it slow. Point to the ADR for that choice.
3. For each choice, give one alternative: a platform built-in, a simpler architecture, or a deletion.
4. For each alternative, estimate the lines of code and the dependencies that it removes.
5. Compare the trend in `history.json` from input 2 for the same 2 weeks: `timings_ms`, `deps`, `loc`, `binary_bytes` and `bundle_gzip_bytes`. Name any line that went up.
6. Rank the alternatives by effort against gain.

## The two questions

Answer both for every task in the last 2 weeks where a person had to correct the agent, repeat a prompt, or explain the same thing again. Use the session logs, PR review comments and fix-up commits as evidence.

1. How can the next agent do this task right without that prompt? Name the rule, the check or the doc that would have made the prompt unnecessary.
2. What would the agent complain about in this repo? Name the slow command, the missing doc, the confusing name or the check that failed for no good reason.

## Write the lessons back

1. For each answer to question 1, add or change one rule in AGENTS.md. Give the rule an enforcer, or write "review only".
2. When the lesson is about one area, such as testing or deploys, put it in the matching file in `docs/` and link that file from AGENTS.md.
3. For each answer to question 2, fix it when the fix is a doc or a script. Otherwise list it in the report with a proposed fix.
4. Do not write a lesson that no evidence supports.

## Report

Write one table, ranked:

| Rank | Slow task | Stack choice (ADR) | Alternative | LOC removed (estimate) | Deps removed | Effort | Evidence |

After the table, list the metric lines that went up in the 2 weeks, with the first and last values.

Then list the two questions with their answers, and the file and line of each lesson that you wrote back.

Give a source for each claim: a commit SHA, a PR number, a metrics line with its run ID, or an ADR. Mark an estimate as an estimate.

If a stack change looks worth doing, say that it needs a new ADR. Stop there. Do not start the change.
