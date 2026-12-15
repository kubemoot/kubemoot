#!/usr/bin/env bash
# Decides, from the state and never from a clock, which release candidate the Staging install test
# installs: the operator chart candidate that carries the checked-out commit (the staged commit).
#
# The candidate is current when no component's sources moved past its newest candidate and the
# newest chart candidate recorded the chart sources, install test and pinned versions this commit
# has (candidate-state.sh, the rule the reconcile job uses). Until then this waits, reading the
# state of the release runs and the tags again each time:
#   - a component behind this commit whose release is queued or running: wait for it;
#   - a component behind with no release building it: fail at once, naming the command;
#   - the chart candidate behind and a chart release queued or running: wait for it;
#   - the chart candidate behind and the chart release for this commit (or a newer one) finished: the
#     candidate is still behind, so fail, naming the run;
#   - the chart candidate behind and no chart release for this commit yet: wait. A component release that
#     finished and succeeded starts the chart release through workflow_run; until a chart run was created
#     after that release's updatedAt, the start is still to come. With no component release either,
#     reconcile-candidates.yaml (the steward's scheduled job) dispatches the missing release, as it does for
#     a component; this script dispatches nothing.
# No count of quiet reads decides anything. The deadline is the only safety net, for a release that never
# finishes or starts; the normal path never reaches it.
#
# Usage: install-candidate.sh   (run in a checkout of the staged commit with its tags)
# Environment: GH_TOKEN (actions: read) and GH_REPO or GITHUB_REPOSITORY (OWNER/REPO);
#   INSTALL_CANDIDATE_POLL seconds between reads (default 30), INSTALL_CANDIDATE_DEADLINE seconds in all
#   (default 5400), INSTALL_CANDIDATE_FETCH the command that refreshes the tags before each read (default
#   git fetch --quiet --tags --force origin); GITHUB_OUTPUT, GITHUB_STEP_SUMMARY.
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

# chart_rows: one line per chart release run, newest first: "status conclusion event headSha createdAt url".
# Fails when the runs cannot be read.
chart_rows() {
  local rows
  rows=$(gh run list --repo "$repo" --workflow "$CHART_WORKFLOW" --branch main --limit 20 \
    --json status,conclusion,event,headSha,createdAt,url \
    --jq '"ok", (.[] | "\(.status) \(.conclusion // "none") \(.event) \(.headSha) \(.createdAt) \(.url)")') || return 1
  [ "${rows%%$'\n'*}" = ok ] || return 1
  sed 1d <<<"$rows"
}

# component_finished NAME: "conclusion updatedAt url" of the newest finished release run of the component that
# builds the checked-out commit or a newer one, nothing when there is none. Fails when the runs cannot be read.
component_finished() {
  local rows status conclusion sha updated url
  rows=$(gh run list --repo "$repo" --workflow "$(component_workflow "$1")" --branch main --limit 20 \
    --json status,conclusion,headSha,updatedAt,url \
    --jq '"ok", (.[] | select(.status == "completed") | "\(.conclusion // "none") \(.headSha) \(.updatedAt) \(.url)")') || return 1
  [ "${rows%%$'\n'*}" = ok ] || return 1
  while read -r conclusion sha updated url; do
    [ -n "$conclusion" ] && [ "$conclusion" != ok ] || continue
    builds_this_commit "$sha" || continue
    echo "${conclusion} ${updated} ${url}"
    return 0
  done <<<"$rows"
}

# newest_component_finished: "conclusion updatedAt url" of the newest finished component release run (any
# component the chart pins) that builds the checked-out commit, nothing when there is none.
newest_component_finished() {
  local name found all=""
  # Collected in this shell, not piped, so an unreadable run fails the function instead of a subshell.
  for name in $(components); do
    found=$(component_finished "$name") || return 1
    [ -z "$found" ] || all+="${found}"$'\n'
  done
  [ -z "$all" ] || sort -k2 <<<"${all%$'\n'}" | tail -n 1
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

# chart_for_commit ROWS: "active" when a chart release run that builds this commit or a newer one is queued or running,
# else "finished CONCLUSION URL" for the newest finished one, else nothing.
chart_for_commit() {
  local status conclusion event sha created url finished=""
  while read -r status conclusion event sha created url; do
    [ -n "$status" ] || continue
    builds_this_commit "$sha" || continue
    if [ "$status" != completed ]; then echo active; return 0; fi
    [ -n "$finished" ] || finished="finished ${conclusion} ${url}"
  done <<<"$1"
  [ -z "$finished" ] || echo "$finished"
}

# chart_started_since ROWS TIME: yes when a chart release run that a component release started (event workflow_run)
# was created at or after TIME (ISO 8601 times compare as text), no otherwise.
chart_started_since() {
  local status conclusion event sha created url
  while read -r status conclusion event sha created url; do
    if [ "$event" = workflow_run ] && ! [ "$created" \< "$2" ]; then echo yes; return 0; fi
  done <<<"$1"
  echo no
}

# chart_failed_since ROWS TIME: the url of a finished chart run that a component release started (event workflow_run)
# at or after TIME and that failed (failure, timed_out or startup_failure), whatever commit it built; nothing otherwise.
chart_failed_since() {
  local status conclusion event sha created url
  while read -r status conclusion event sha created url; do
    if [ "$event" != workflow_run ] || [ "$status" != completed ] || [ "$created" \< "$2" ]; then continue; fi
    case "$conclusion" in failure | timed_out | startup_failure) echo "$url"; return 0 ;; esac
  done <<<"$1"
}

# chart_verdict: the chart candidate is behind this commit. Wait for a chart release that is running or still to
# start; fail when the chart release for this commit (or a newer one) finished and left the candidate behind.
chart_verdict() {
  local rows seen comp conclusion updated url
  rows=$(chart_rows) || { echo "fail could not read the runs of ${CHART_WORKFLOW}"; return; }
  seen=$(chart_for_commit "$rows")
  case "$seen" in
    active) echo "wait the chart release is queued or running"; return ;;
    finished*) read -r _ conclusion url <<<"$seen"
      echo "fail the chart release finished (${conclusion}) for this commit or a newer one and the candidate is still behind: ${url}"
      return ;;
  esac
  comp=$(newest_component_finished) || { echo "fail could not read the component release runs"; return; }
  read -r conclusion updated url <<<"$comp"
  if [ "$conclusion" = success ] && [ -n "$(chart_failed_since "$rows" "$updated")" ]; then
    echo "fail the chart release the component release started failed: $(chart_failed_since "$rows" "$updated")"
    return
  fi
  if [ "$conclusion" = success ] && [ "$(chart_started_since "$rows" "$updated")" = no ]; then
    echo "wait the component release ${url} succeeded and has not started the chart release yet"
    return
  fi
  echo "wait no ${CHART_WORKFLOW} run builds this commit yet (reconcile-candidates dispatches a missing release)"
}

# decide: one read of the state: "ready TAG", "wait WHY" or "fail WHY".
decide() {
  local all found rc=0 kind line
  all=$(pins)
  found=$(stale_pin_records HEAD "$all") || rc=$?
  if [ "$rc" -ne 0 ]; then
    echo "fail the candidates cannot be compared with this commit: $(pin_records_text "$found" | tr '\n' ' ')"
    return
  fi
  while IFS=$'\t' read -r kind line; do
    [ "$kind" = stale ] || continue
    component_verdict "${line%% *}"
    return
  done <<<"$found"
  if chart_is_behind "$all"; then chart_verdict; return; fi
  echo "ready ${CHART_PREFIX}$(newest_candidate "$CHART_PREFIX")"
}

main() {
  local deadline verdict kind rest
  deadline=$((SECONDS + ${INSTALL_CANDIDATE_DEADLINE:-5400}))
  git rev-parse HEAD >/dev/null
  while true; do
    # The tags a release creates after this job started: read them again before each decision.
    if ! ${INSTALL_CANDIDATE_FETCH:-git fetch --quiet --tags --force origin}; then
      say "No install candidate: could not refresh the tags"
      return 1
    fi
    verdict=$(decide)
    kind="${verdict%% *}"
    rest="${verdict#* }"
    case "$kind" in
      ready)
        say "Installing the release candidate ${rest}, current for $(git rev-parse --short HEAD)"
        echo "rc_tag=${rest}" >> "${GITHUB_OUTPUT:-/dev/stdout}"
        return 0 ;;
      fail) say "No install candidate: ${rest}"; return 1 ;;
      *) echo "Waiting: ${rest}" ;;
    esac
    # The only safety net: the state above decides everything else.
    if [ "$SECONDS" -ge "$deadline" ]; then say "No install candidate: still waiting at the deadline (${rest})"; return 1; fi
    sleep "${INSTALL_CANDIDATE_POLL:-30}"
  done
}

main "$@"
