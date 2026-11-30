#!/usr/bin/env bash
# Makes a held operator chart visible. release-operator-chart.sh builds no chart candidate
# while a pinned image is older than the code at HEAD (chart-image-pairing.sh), and records
# the stale pins, one line each, in a file. Normally the component's own release is still
# running, finishes, and triggers the chart release again, so the hold is only a wait.
# When no release of that component is running, nothing will ever clear the hold (its build
# failed or was cancelled, or it released nothing): the operator fix then sits unreleased
# until someone finds the warning in a log. This script turns that into a failed job, which
# shows red and emails, naming the component and the command that recovers it.
#
# Usage: report-held-chart.sh HELD_FILE
#   HELD_FILE  lines "NAME VERSION: N commit(s) after SHA touch its sources; build it:
#              gh workflow run release-NAME.yaml -f force_release=true"
# Environment: GH_TOKEN (actions read), and GH_REPO or GITHUB_REPOSITORY (OWNER/REPO whose
# runs are read). GITHUB_STEP_SUMMARY, when set, receives the same report.
# A release counts as running when it is queued or in progress on main (a run started from
# another branch is not counted). A chart run started by hand right after a push can read the
# runs before the component's own push-triggered run exists; the run that a component release
# triggers when it finishes always finds that component's run, so it is the one this guards.
# The plan read the tags when the job checked out the repository, and this script reads the
# runs a few seconds to minutes later, so a component release that tagged its image and
# finished in between looks like "nothing will clear this hold" although the hold is already
# cleared (and that release's own completion has queued another chart run). So before it
# calls a hold stuck it asks the remote, which is state and not a guess: a candidate tag
# newer than the held one means the plan was stale, a wait. When the tags are the same and
# no release runs, the component release is dispatched with force_release (it built nothing
# for those commits), the chart run its completion triggers finishes the job, and this run
# waits. A forced release of that component that already finished and left the hold in place
# is not repeated: it fails with the recovery command, so a release that keeps building
# nothing cannot loop. Dispatching needs gh and actions: write.
# Exit status: 0 when every held component has a release running, a newer candidate, or a
# release just dispatched (a wait); 1 when one has none and cannot be dispatched, or its runs
# cannot be read, or a line names no workflow. Tested by test-report-held-chart.sh.
set -euo pipefail

file="${1:?usage: report-held-chart.sh HELD_FILE}"
[ -f "$file" ] || { echo "report-held-chart: no such file: ${file}" >&2; exit 64; }
repo="${GH_REPO:-${GITHUB_REPOSITORY:?GH_REPO or GITHUB_REPOSITORY must name the repository}}"
# shellcheck source=/dev/null
source "$(dirname "${BASH_SOURCE[0]}")/chart-components.sh"

# running WORKFLOW: the number of runs on main that have not finished (queued or running);
# a workflow with no runs at all has none. Fails when the runs cannot be read or the answer
# is not a number.
running() {
  local count
  if [ -z "${HELD_CHART_USE_API:-}" ] && command -v gh >/dev/null 2>&1; then
    count=$(gh run list --repo "$repo" --workflow "$1" --branch main --limit 20 --json status \
      --jq '[.[] | select(.status != "completed")] | length') || return 1
  else
    count=$(api_running "$1") || return 1
  fi
  [[ "$count" =~ ^[0-9]+$ ]] || return 1
  echo "$count"
}

# api_running WORKFLOW: the same count from the GitHub REST API, for runners without gh
# (HELD_CHART_USE_API=1 forces it, for tests);
# each run object carries one top-level "status".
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
    echo "::notice title=Operator chart waits for ${component}::${workflow} is running; the chart release follows when it succeeds. ${line}"
    return 0
  fi
  if ! newer=$(newer_candidate "$component" "$version"); then
    echo "::error title=Operator chart held: ${component}::Could not read the tags of ${component} from the remote. ${line}"
    return 1
  fi
  if [ -n "$newer" ]; then
    echo "::notice title=Operator chart waits for ${component}::${component} ${newer} was tagged after this run read the tags (it planned against ${version}); that release's completion runs the chart release again. ${line}"
    return 0
  fi
  event=$(last_run_event "$workflow") || event="unreadable"
  if [ "$event" != "workflow_dispatch" ] && [ "$event" != "unreadable" ] && dispatch "$workflow" 2>/dev/null; then
    echo "::notice title=Operator chart dispatched ${component}::No ${workflow} run was running and none had built these commits, so it was started with force_release; the chart release follows when it succeeds. ${line}"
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
