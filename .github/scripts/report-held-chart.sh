#!/usr/bin/env bash
# Makes a held operator chart visible. release-operator-chart.sh builds no chart candidate
# while a pinned image is older than the code at HEAD (chart-image-pairing.sh), and records
# the stale pins, one line each, in a file.
#
# What resumes the chart is an event, never a wait in this job. Each component release
# workflow ends, when it was started by workflow_dispatch and succeeded on main, with a job
# (dispatch-chart.yaml) that dispatches release-chart.yaml: a run started with GITHUB_TOKEN raises
# no workflow_run event, so a release that was itself dispatched (a forced release) would otherwise
# never run the chart again. A release started by a push already runs the chart through
# workflow_run, so it has no such job and no chart run is doubled. Every chart run decides again
# from the state (the operator-chart concurrency group, cancel-in-progress: false, keeps one pending
# run): when
# another component is still missing it holds (this script) and dispatches nothing new; when
# every pin is current it releases.
#
# A run started by a push (a change under test/quickstart) never runs this script: that push may also
# start the held component's own release at the same moment, which this script could not yet see and
# would answer with a second, forced release. The workflow ends such a hold with a notice, and the
# component's release runs the chart through workflow_run when it finishes.
#
# This script handles the hold. For each held component:
#  - a release of it is queued or running on main for this commit or a newer one: a wait, since
#    that release dispatches the chart when it succeeds;
#  - a candidate tag newer than the held one on the remote: the plan was stale, a wait;
#  - otherwise nothing will clear the hold (its build failed or was cancelled, or it released
#    nothing for these commits): the component release is dispatched with force_release, and its
#    last job dispatches the chart when it succeeds. A forced release that already finished and
#    left the hold in place is not repeated: the job fails with the recovery command, so a
#    release that keeps building nothing cannot loop. A forced release that fails leaves the job
#    red (the next chart run reports it), naming the component and the command that recovers it.
# The plan read the tags when the job checked out the repository, and this script reads the
# runs a few seconds to minutes later, so a component release that tagged its image and
# finished in between looks like "nothing will clear this hold" although the hold is already
# cleared; asking the remote for the tags is state and not a guess. Dispatching needs gh and
# actions: write.
#
# Usage: report-held-chart.sh HELD_FILE
#   HELD_FILE  lines "NAME VERSION: N commit(s) after SHA touch its sources; build it:
#              gh workflow run release-NAME.yaml -f force_release=true"
# Environment: GH_TOKEN (actions read and write), and GH_REPO or GITHUB_REPOSITORY (OWNER/REPO
# whose runs are read). GITHUB_STEP_SUMMARY, when set, receives the same report.
# Exit status: 0 when every held component has a release running or a newer candidate, or its
# release was just dispatched (a wait: the chart follows that release); 1 when one has none and
# cannot be dispatched, or its runs cannot be read, or a line names no workflow. Tested by
# test-report-held-chart.sh.
set -euo pipefail

file="${1:?usage: report-held-chart.sh HELD_FILE}"
[ -f "$file" ] || { echo "report-held-chart: no such file: ${file}" >&2; exit 64; }
repo="${GH_REPO:-${GITHUB_REPOSITORY:?GH_REPO or GITHUB_REPOSITORY must name the repository}}"
# shellcheck source=/dev/null
source "$(dirname "${BASH_SOURCE[0]}")/chart-components.sh"

# running WORKFLOW: the number of runs on main that have not finished (queued or running) and
# build this commit or a newer one. A run of an older commit does not count: it will not clear a
# hold for code it does not contain. A commit this checkout does not know counts, as newer. A
# workflow with no runs at all has none. Fails when the runs cannot be read or the answer is not a
# number.
running() {
  local count rows sha
  if [ -z "${HELD_CHART_USE_API:-}" ] && command -v gh >/dev/null 2>&1; then
    # "ok" and the head commits of the unfinished runs: an answer without "ok" is not an answer.
    rows=$(gh run list --repo "$repo" --workflow "$1" --branch main --limit 20 --json status,headSha \
      --jq '"ok " + ([.[] | select(.status != "completed") | .headSha] | join(" "))') || return 1
    [[ "$rows" == ok* ]] || return 1
    count=0
    for sha in ${rows#ok}; do
      if builds_this_commit "$sha"; then count=$((count + 1)); fi
    done
  else
    count=$(api_running "$1") || return 1
  fi
  [[ "$count" =~ ^[0-9]+$ ]] || return 1
  echo "$count"
}

# builds_this_commit SHA: whether a run of commit SHA builds the checked-out commit or one after it.
builds_this_commit() {
  local head
  head=$(git rev-parse HEAD 2>/dev/null) || return 0
  [ "$1" = "$head" ] && return 0
  git cat-file -e "$1^{commit}" 2>/dev/null || return 0
  git merge-base --is-ancestor "$head" "$1" 2>/dev/null
}

# api_running WORKFLOW: the count of runs that have not finished from the GitHub REST API, for
# runners without gh (HELD_CHART_USE_API=1 forces it, for tests). It counts every unfinished run
# of the workflow on main, not only those of this commit or later: without gh nothing is
# dispatched anyway, and an unfinished run is a wait; each run object carries one top-level
# "status".
api_running() {
  local body
  body=$(curl -fsS -H "Authorization: Bearer ${GH_TOKEN:?GH_TOKEN is needed to read workflow runs}" \
    -H "Accept: application/vnd.github+json" \
    "${GITHUB_API_URL:-https://api.github.com}/repos/${repo}/actions/workflows/$1/runs?branch=main&per_page=20") || return 1
  grep -q '"workflow_runs"' <<<"$body" || return 1
  grep -o '"status": *"[a-z_]*"' <<<"$body" | grep -vc '"completed"' || true
}

# newer_candidate COMPONENT VERSION: prints the newest candidate version of the component on
# the remote when it is newer than VERSION, nothing when VERSION is the newest. Fails when the
# remote cannot be read. Tags are read from origin, not from the checkout, which is the stale
# read this guards against.
newer_candidate() {
  local prefix tags newest
  prefix="$(component_tag_prefix "$1")"
  tags=$(git ls-remote --tags --refs origin "refs/tags/${prefix}[0-9]*-rc.*") || return 1
  newest=$(sed -E 's#^[^[:space:]]+[[:space:]]+refs/tags/##; s#^'"${prefix}"'##' <<<"$tags" | { grep -E '^[0-9]+\.[0-9]+\.[0-9]+-rc\.[0-9]+$' || true; } \
    | sort -V | tail -n 1)
  [ -n "$newest" ] && [ "$newest" != "$2" ] && [ "$(printf '%s\n%s\n' "$2" "$newest" | sort -V | tail -n 1)" = "$newest" ] && echo "$newest"
  return 0
}

# last_run_event WORKFLOW: the event of the newest finished run on main ("workflow_dispatch"
# for a forced release), nothing when there is none. Fails when the runs cannot be read.
last_run_event() {
  command -v gh >/dev/null 2>&1 || return 1
  gh run list --repo "$repo" --workflow "$1" --branch main --limit 20 --json status,event \
    --jq '[.[] | select(.status == "completed")][0].event // ""'
}

# dispatch WORKFLOW: starts the component release with force_release on main.
dispatch() {
  command -v gh >/dev/null 2>&1 || return 1
  gh workflow run "$1" --repo "$repo" --ref main -f force_release=true
}

report() {
  local line="$1" component version workflow count newer event
  component="${line%% *}"
  version="${line#* }"; version="${version%%:*}"
  workflow=$(sed -n 's/.*gh workflow run \([A-Za-z0-9._-]*\.yaml\).*/\1/p' <<<"$line")
  if [ -z "$workflow" ]; then
    echo "::error title=Operator chart held::${line}"
    return 1
  fi
  if ! count=$(running "$workflow"); then
    echo "::error title=Operator chart held: ${component}::Could not read the runs of ${workflow}. ${line}"
    return 1
  fi
  if [ "$count" -gt 0 ]; then
    echo "::notice title=Operator chart waits for ${component}::${workflow} is queued or running for this commit; its last job dispatches the chart release when it succeeds. ${line}"
    return 0
  fi
  if ! newer=$(newer_candidate "$component" "$version"); then
    echo "::error title=Operator chart held: ${component}::Could not read the tags of ${component} from the remote. ${line}"
    return 1
  fi
  if [ -n "$newer" ]; then
    echo "::notice title=Operator chart waits for ${component}::${component} ${newer} was tagged after this run read the tags (it planned against ${version}); that release's completion and its last job run the chart release again. ${line}"
    return 0
  fi
  event=$(last_run_event "$workflow") || event="unreadable"
  if [ "$event" != "workflow_dispatch" ] && [ "$event" != "unreadable" ] && dispatch "$workflow" 2>/dev/null; then
    echo "::notice title=Operator chart dispatched ${component}::No ${workflow} run was running and none had built these commits, so it was started with force_release; its last job dispatches the chart release when it succeeds. ${line}"
    return 0
  fi
  echo "::error title=Operator chart held: ${component}::No ${workflow} run is running, so nothing will clear this hold. ${line%%; build it:*}. Recover: ${line##*build it: }"
  return 1
}

held=0
while IFS= read -r line; do
  [ -n "$line" ] || continue
  rc=0
  out=$(report "$line") || rc=$?
  printf '%s\n' "$out"
  [ -z "${GITHUB_STEP_SUMMARY:-}" ] || sed -E 's/^::(error|notice) title=(([^:]|:[^:])*)::/- **\2**: /' <<<"$out" >> "$GITHUB_STEP_SUMMARY"
  [ "$rc" -eq 0 ] || held=1
done < "$file"
exit "$held"
