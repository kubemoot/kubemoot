#!/usr/bin/env bash
# Prints a warning when the Short CI of a commit took longer than its time budget, naming the
# slowest jobs. The Short CI exists to be short: a run past the budget means a job grew, and
# the warning says which one, so it is moved to a later tier (medium or long tests run in
# Staging) or sped up. It never fails the build.
#
# The span is the first check run's start to the last one's completion, ignoring the gate and
# this job themselves (they only wait).
#
# Usage: ci-time-budget.sh SHA
# Environment: GH_TOKEN (checks: read); GH_REPO or GITHUB_REPOSITORY (OWNER/REPO);
#   BUDGET_SECONDS (default 480); IGNORE (a jq regex of check names to leave out, default
#   the gate and this job). Exit status: 0 always for a measurement, 64 for a usage error.
# Tested by test-ci-time-budget.sh.
set -euo pipefail

sha="${1:-}"
[[ "$sha" =~ ^[0-9a-f]{40}$ ]] || { echo "usage: ci-time-budget.sh SHA (40 hex characters)" >&2; exit 64; }
repo="${GH_REPO:-${GITHUB_REPOSITORY:-}}"
[ -n "$repo" ] || { echo "ci-time-budget: GH_REPO or GITHUB_REPOSITORY must name the repository" >&2; exit 64; }
budget="${BUDGET_SECONDS:-480}"
ignore="${IGNORE:-^((all-checks / )?all-checks|time-budget|CodeQL.*|Analyze \\(.*\\)|languages)\$}"

if ! runs="$(gh api --paginate "repos/${repo}/commits/${sha}/check-runs?per_page=100" | jq -s '[.[].check_runs[]]')"; then
  echo "::notice::the check runs of ${sha} could not be read; no time budget report"
  exit 0
fi

report="$(jq -r --arg ignore "$ignore" --argjson budget "$budget" '
  [ .[] | select((.name | test($ignore) | not) and .started_at != null and .completed_at != null)
    | {name, start: (.started_at | fromdateiso8601), end: (.completed_at | fromdateiso8601)} ] as $r
  | if ($r | length) == 0 then empty else
    (($r | map(.end) | max) - ($r | map(.start) | min)) as $span
    | if $span <= $budget then "ok \($span)"
      else "over \($span) " + ($r | map(. + {d: (.end - .start)}) | sort_by(-.d) | .[0:5]
        | map("\(.name) (\(.d)s)") | join(", ")) end
  end' <<<"$runs")"

case "$report" in
  "") echo "No finished check runs to measure." ;;
  ok*) echo "Short CI finished in ${report#ok } s, within the ${budget} s budget." ;;
  over*)
    rest="${report#over }"; span="${rest%% *}"; slow="${rest#* }"
    echo "::warning title=Short CI over its ${budget} s budget::The Short CI took ${span} s. Slowest jobs: ${slow}. Move slow tests to the medium or long tier (docs/community/development.md) or speed the job up."
    ;;
esac
