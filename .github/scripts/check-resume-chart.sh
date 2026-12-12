#!/usr/bin/env bash
# Keeps the event flow that resumes the operator chart in step: every workflow the chart release
# listens to (the workflow_run list of release-chart.yaml, which is what the held check can name)
# ends, when it was started by workflow_dispatch and succeeded on main (and only then: a push-started
# release already starts the chart through workflow_run), with a job that dispatches release-chart.yaml
# through the one shared reusable workflow, dispatch-chart.yaml, with no override of its own; that workflow can dispatch (actions: write) and runs the
# shared script; and the chart release serializes its runs without cancelling a running one.
#
# Usage: check-resume-chart.sh [REPO_ROOT]   (exit 0 = in step, 1 = a problem, printed one per line)
# Tested by test-check-resume-chart.sh.
set -euo pipefail

root="${1:-.}"
wf="${root}/.github/workflows"
problems=0
fail() { echo "check-resume-chart: $*" >&2; problems=$((problems + 1)); }

chart="${wf}/release-chart.yaml"
[ -f "$chart" ] || { echo "check-resume-chart: no ${chart}" >&2; exit 1; }

# The names listed under workflow_run: workflows:
names=$(awk '/^    workflows:/{f=1;next} f&&/^      - /{sub(/^      - /,"");print;next} f{exit}' "$chart")
[ -n "$names" ] || fail "release-chart.yaml lists no workflow under workflow_run"

# file_of NAME: the workflow file whose name: is NAME.
file_of() {
  local f
  for f in "${wf}"/release*.yaml; do
    [ "$(sed -n 's/^name: *//p' "$f" | head -n 1)" = "$1" ] && { echo "$f"; return 0; }
  done
  return 1
}

# job_body FILE JOB: the lines of one top-level job.
job_body() { awk -v j="  $2:" '$0==j{f=1;print;next} f&&/^  [A-Za-z0-9_-]+:/{exit} f{print}' "$1"; }

while IFS= read -r name; do
  [ -n "$name" ] || continue
  if ! f=$(file_of "$name"); then fail "no release workflow is named '${name}', which release-chart.yaml listens to"; continue; fi
  job=$(job_body "$f" resume-chart)
  base=$(basename "$f")
  [ -n "$job" ] || { fail "${base} has no resume-chart job, so a forced release would not run the chart"; continue; }
  grep -q '^  release:$' "$f" || fail "${base} has no job named release, which resume-chart needs"
  grep -q '^    needs: release$' <<<"$job" || fail "${base}: resume-chart does not need the release job"
  # Exactly this condition: a push-started release already starts the chart, so this job must not run for it.
  grep -qxF "    if: github.event_name == 'workflow_dispatch' && needs.release.result == 'success' && github.ref == 'refs/heads/main'" <<<"$job" ||
    fail "${base}: resume-chart's condition is not exactly: github.event_name == 'workflow_dispatch' && needs.release.result == 'success' && github.ref == 'refs/heads/main'"
  if grep -qE '^    (with|secrets):' <<<"$job"; then fail "${base}: resume-chart passes with: or secrets: to dispatch-chart.yaml, which takes none"; fi
  grep -q 'actions: write' <<<"$job" || fail "${base}: resume-chart lacks actions: write"
  grep -q 'uses: ./.github/workflows/dispatch-chart.yaml$' <<<"$job" || fail "${base}: resume-chart does not use the shared dispatch-chart.yaml"
done <<<"$names"

d="${wf}/dispatch-chart.yaml"
if [ -f "$d" ]; then
  grep -q 'workflow_call:' "$d" || fail "dispatch-chart.yaml is not a reusable workflow"
  grep -q 'actions: write' "$d" || fail "dispatch-chart.yaml lacks actions: write"
  grep -q 'dispatch-chart.sh' "$d" || fail "dispatch-chart.yaml does not run dispatch-chart.sh"
else
  fail "no dispatch-chart.yaml"
fi

grep -q '^      group: operator-chart$' "$chart" || fail "release-chart.yaml no longer serializes in the operator-chart group"
grep -q '^      cancel-in-progress: false$' "$chart" || fail "release-chart.yaml's group may cancel a running chart run: dispatches would cancel the run that is releasing"
if grep -q 'timeout-minutes' "$chart"; then fail "release-chart.yaml sets a timeout: the chart job does not wait for anything"; fi
if grep -q 'HELD_CHART_WAIT_SECONDS' "${root}/.github/scripts/report-held-chart.sh" 2>/dev/null; then fail "report-held-chart.sh waits: the chart is resumed by events, not by a job that polls"; fi

# A push-started chart run (a change under test/quickstart) can race the component release the same push
# starts, so its held plan must not run the report, which could dispatch a second release.
grep -qxF "        if: steps.plan.outputs.held == 'true' && github.event_name != 'push'" "$chart" ||
  fail "release-chart.yaml: the held-chart report does not exclude a push-started run"
grep -qxF "        if: steps.plan.outputs.held == 'true' && github.event_name == 'push'" "$chart" ||
  fail "release-chart.yaml: a held chart in a push-started run has no notice step"

[ "$problems" -eq 0 ] && echo "check-resume-chart: ok" || exit 1
