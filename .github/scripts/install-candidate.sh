#!/usr/bin/env bash
# Decides, from the state and never from a clock, which release candidate the Staging install test
# installs: the operator chart candidate that carries the checked-out commit (the staged commit).
#
# The candidate is current when no component's sources moved past its newest candidate and the
# newest chart candidate recorded the chart sources, install test and pinned versions this commit
# has (candidate-state.sh, the rule the reconcile job uses). Until then this waits, reading the
# state of the release runs again each time:
#   - a component behind this commit whose release is queued or running: wait for it;
#   - the chart candidate behind and a chart release queued or running: wait for it;
#   - a component behind with no release building it, or a chart release that FAILED for this
#     commit or a newer one: fail at once, naming the run;
#   - the chart candidate behind and nothing building it for IDLE_POLLS reads in a row (the
#     moment between a component's release finishing and the chart release it starts): fail.
# The deadline is a safety net for a release that never finishes; the normal path never reaches it.
# This reads only: it dispatches nothing (the steward's reconcile job and `gh workflow run` do that).
#
# Usage: install-candidate.sh   (run in a checkout of the staged commit with every tag)
# Environment: GH_TOKEN (actions: read) and GH_REPO or GITHUB_REPOSITORY (OWNER/REPO);
#   INSTALL_CANDIDATE_POLL seconds between reads (default 30), INSTALL_CANDIDATE_IDLE_POLLS (default 6),
#   INSTALL_CANDIDATE_DEADLINE seconds in all (default 5400); GITHUB_OUTPUT, GITHUB_STEP_SUMMARY.
# Output (key=value lines, appended to GITHUB_OUTPUT when set): rc_tag=operator-chart-vX.Y.Z-rc.N
# Exit status: 0 the candidate is current, 1 a failure or the deadline, 64 a usage error.
# Tested by test-install-candidate.sh.
set -euo pipefail

repo="${GH_REPO:-${GITHUB_REPOSITORY:?GH_REPO or GITHUB_REPOSITORY must name the repository}}"
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=/dev/null
source "${here}/candidate-state.sh"
# shellcheck source=/dev/null
source "${here}/run-state.sh"

# say MESSAGE: to the log and the step summary.
say() {
  echo "$1"
  [ -z "${GITHUB_STEP_SUMMARY:-}" ] || echo "- $1" >> "$GITHUB_STEP_SUMMARY"
}

# failed_chart_run: the url of the newest finished chart release run for this commit or a newer one when it
# failed, nothing otherwise. Fails when the runs cannot be read.
failed_chart_run() {
  local rows conclusion sha url
  rows=$(gh run list --repo "$repo" --workflow "$CHART_WORKFLOW" --branch main --limit 20 --json status,conclusion,headSha,url \
    --jq '"ok", (.[] | select(.status == "completed") | "\(.conclusion) \(.headSha) \(.url)")') || return 1
  [ "${rows%%$'\n'*}" = ok ] || return 1
  while read -r conclusion sha url; do
    [ -n "$conclusion" ] && [ "$conclusion" != ok ] || continue
    builds_this_commit "$sha" || continue
    # The newest finished run that builds this commit decides: an older failure that a later run fixed is history.
    case "$conclusion" in failure | timed_out | startup_failure) echo "$url" ;; esac
    return 0
  done <<<"$rows"
}

# component_verdict NAME: wait, or fail, for a component whose sources moved past its newest candidate.
component_verdict() {
  local workflow state
  workflow=$(component_workflow "$1")
  state=$(run_state "$workflow") || { echo "fail could not read the runs of ${workflow}"; return; }
  if [ "$state" = active ]; then
    echo "wait ${1} is behind this commit and ${workflow} is queued or running"
  else
    echo "fail ${1} is behind this commit and no ${workflow} run builds it: gh workflow run ${workflow} --ref main -f force_release=true"
  fi
}

# chart_verdict: the chart candidate is behind this commit: wait for its release, fail when it failed, or report idle.
chart_verdict() {
  local state url
  state=$(run_state "$CHART_WORKFLOW") || { echo "fail could not read the runs of ${CHART_WORKFLOW}"; return; }
  if [ "$state" = active ]; then echo "wait the chart release is queued or running"; return; fi
  url=$(failed_chart_run) || { echo "fail could not read the finished runs of ${CHART_WORKFLOW}"; return; }
  if [ -n "$url" ]; then echo "fail the chart release failed for this commit or a newer one: ${url}"; return; fi
  echo "idle the chart candidate is behind this commit and no ${CHART_WORKFLOW} run is building it"
}

# decide: one read of the state: "ready TAG", "wait WHY", "idle WHY" or "fail WHY".
decide() {
  local all found rc=0 line name
  all=$(pins)
  found=$(stale_pins HEAD "$all") || rc=$?
  if [ "$rc" -ne 0 ]; then echo "fail the candidates cannot be compared with this commit: $(tr '\n' ' ' <<<"$found")"; return; fi
  while IFS= read -r line; do
    case "$line" in *"touch its sources"*) ;; *) continue ;; esac
    name="${line%% *}"
    component_verdict "$name"
    return
  done <<<"$found"
  if chart_is_behind "$all"; then chart_verdict; return; fi
  echo "ready ${CHART_PREFIX}$(newest_candidate "$CHART_PREFIX")"
}

main() {
  local deadline idle=0 verdict kind rest
  deadline=$((SECONDS + ${INSTALL_CANDIDATE_DEADLINE:-5400}))
  git rev-parse HEAD >/dev/null
  while true; do
    verdict=$(decide)
    kind="${verdict%% *}"
    rest="${verdict#* }"
    case "$kind" in
      ready)
        say "Installing the release candidate ${rest}, current for $(git rev-parse --short HEAD)"
        echo "rc_tag=${rest}" >> "${GITHUB_OUTPUT:-/dev/stdout}"
        return 0 ;;
      fail) say "No install candidate: ${rest}"; return 1 ;;
      idle)
        idle=$((idle + 1))
        if [ "$idle" -ge "${INSTALL_CANDIDATE_IDLE_POLLS:-6}" ]; then say "No install candidate: ${rest}"; return 1; fi ;;
      *) idle=0; echo "Waiting: ${rest}" ;;
    esac
    if [ "$SECONDS" -ge "$deadline" ]; then say "No install candidate: still waiting at the deadline (${rest})"; return 1; fi
    sleep "${INSTALL_CANDIDATE_POLL:-30}"
  done
}

main "$@"
