#!/usr/bin/env bash
# Reconciles the release candidates with main, from the state and never from an event.
#
# A push starts a component's release workflow only when a person (or a token that raises
# workflow events) made it. A merge by a bot, or by the workflow's own GITHUB_TOKEN, raises no
# push event, so a component whose sources it changed keeps a candidate image built from older
# code, and the operator chart is then held on it. A merge that changes only what the install test
# runs makes no component image at all. This script reads the state instead, on a schedule:
#  - every component (the operator, the dashboard and each image the operator chart stamps) is
#    compared with its newest candidate tag: when a commit after the tagged commit touches the
#    component's release path filter (stale_pins of chart-image-pairing.sh, the rule the chart
#    release uses), its release is dispatched with force_release; its last job dispatches the
#    chart release when it succeeds (dispatch-chart.yaml);
#  - when no component is behind, the newest chart candidate is compared with main: when the
#    chart sources, the install test or a pinned candidate version differs from what the candidate
#    recorded in its tag message (chart_source_manifest of chart-sources.sh), the chart release is
#    dispatched.
# A release is dispatched only when no run of it that builds this commit or a newer one is
# queued or running (run_state in run-state.sh), and never again when a forced run for this
# commit or a newer one has already finished and left the state behind: that fails the job with
# the recovery command, so a release that builds nothing cannot loop.
#
# A release sitting (RELEASE_SITTING, the organization variable release-preflight.sh --freeze sets,
# passed in the environment) freezes main's candidates: while it is non-empty the script dispatches
# nothing and succeeds.
# After a dispatch the script waits by state until the run is listed (run_state active, or a
# finished run), bounded by RECONCILE_APPEAR_SECONDS (default 60), so the next tick sees it and
# does not dispatch a second time; a run that never appears is a warning.
#
# Usage: reconcile-candidates.sh   (run in a checkout of main with every tag)
# Environment: RELEASE_SITTING, GH_TOKEN (actions: write) and GH_REPO or GITHUB_REPOSITORY (OWNER/REPO). RECONCILE_DRY_RUN=true
# reports what would be dispatched and dispatches nothing. GITHUB_STEP_SUMMARY, when set, receives the report.
# Exit status: 0 when every candidate is current or its release is running or was dispatched; 1 when
# a release was forced and the state is still behind, a state or the runs cannot be read, or a dispatch is refused.
# Tested by test-reconcile-candidates.sh.
set -euo pipefail

repo="${GH_REPO:-${GITHUB_REPOSITORY:?GH_REPO or GITHUB_REPOSITORY must name the repository}}"
here="$(dirname "${BASH_SOURCE[0]}")"
# shellcheck source=/dev/null
source "${here}/chart-image-pairing.sh"
# shellcheck source=/dev/null
source "${here}/chart-sources.sh"
# shellcheck source=/dev/null
source "${here}/run-state.sh"

CHART_PREFIX="operator-chart-v"
CHART_WORKFLOW="release-chart.yaml"
OPERATOR_VALUES="operator/chart/kubemoot-operator/values.yaml"
failed=0
behind=0 # how many components components_behind found behind main

# say LEVEL TITLE MESSAGE: a workflow annotation, copied into the step summary.
say() {
  echo "::${1} title=${2}::${3}"
  [ -z "${GITHUB_STEP_SUMMARY:-}" ] || echo "- **${2}**: ${3}" >> "$GITHUB_STEP_SUMMARY"
}

# newest_candidate PREFIX: the version of the newest PREFIXX.Y.Z-rc.N tag reachable from HEAD, nothing when none.
newest_candidate() {
  git tag --merged HEAD --list "${1}[0-9]*-rc.*" | sed "s#^${1}##" \
    | { grep -E '^[0-9]+\.[0-9]+\.[0-9]+-rc\.[0-9]+$' || true; } | sort -V | tail -n 1
}

# components: every component the chart pins a candidate of, one per line.
components() {
  { echo kubemoot-operator; echo dashboard; stamped_images "$OPERATOR_VALUES"; } | awk '!seen[$0]++'
}

# pins: "NAME VERSION" for each component's newest candidate; a component with no candidate has no line.
pins() {
  local name version
  while read -r name; do
    version=$(newest_candidate "$(component_tag_prefix "$name")")
    [ -z "$version" ] || echo "${name} ${version}"
  done < <(components)
}

# dispatch WORKFLOW [ARG...]: starts WORKFLOW on main; false when GitHub refuses.
dispatch() {
  local workflow="$1"
  shift
  [ "${RECONCILE_DRY_RUN:-false}" != true ] || return 0
  gh workflow run "$workflow" --repo "$repo" --ref main "$@" || return 1
  await_run "$workflow"
}

# await_run WORKFLOW: waits until the dispatched run is listed for this commit, so the next tick
# sees it as active. The deadline is a safety net; a run that does not appear is a warning.
await_run() {
  local deadline=$((SECONDS + ${RECONCILE_APPEAR_SECONDS:-60}))
  while [ "$(run_state "$1" 2>/dev/null || echo none)" = none ]; do
    if [ "$SECONDS" -ge "$deadline" ]; then
      say warning "Candidates: ${1} not listed" "The dispatched run did not appear within the deadline; the next tick may dispatch it again."
      return 0
    fi
    sleep "${RECONCILE_APPEAR_POLL:-3}"
  done
}

# release WORKFLOW WHAT [ARG...]: dispatches WORKFLOW for WHAT unless a run builds this commit already.
release() {
  local workflow="$1" what="$2" state mode=""
  shift 2
  [ "${RECONCILE_DRY_RUN:-false}" != true ] || mode=" (dry run)"
  if ! state=$(run_state "$workflow"); then
    say error "Candidates: ${what}" "Could not read the runs of ${workflow}."
    failed=1
    return
  fi
  case "$state" in
    active) say notice "Candidates: ${what} waits" "${workflow} is queued or running for this commit or a newer one." ;;
    forced)
      say error "Candidates: ${what} still behind" \
        "A forced ${workflow} for this commit or a newer one finished and the state is still behind. Recover: gh workflow run ${workflow} --repo ${repo} --ref main $*"
      failed=1 ;;
    *)
      if dispatch "$workflow" "$@"; then
        say notice "Candidates: ${what} dispatched" "${workflow} was started${mode}: ${what} was behind main and nothing was building it."
      else
        say error "Candidates: ${what}" "Could not dispatch ${workflow}. Recover: gh workflow run ${workflow} --repo ${repo} --ref main $*"
        failed=1
      fi ;;
  esac
}

# chart_is_behind PINS: true when the newest chart candidate recorded other chart sources, install
# test or pinned versions than main has. No candidate at all is behind.
chart_is_behind() {
  local latest recorded wanted line
  latest=$(newest_candidate "$CHART_PREFIX")
  [ -n "$latest" ] || return 0
  recorded=$(git tag -l --format='%(contents:body)' "${CHART_PREFIX}${latest}")
  wanted=$(chart_source_manifest HEAD)
  while IFS= read -r line; do
    [ -z "$line" ] || grep -qxF -- "$line" <<<"$recorded" || return 0
  done <<<"$wanted"$'\n'"$1"
  return 1
}

# components_behind PINS: releases every component whose sources moved past its newest candidate,
# counts them in behind, and fails the run when the rule cannot be decided.
components_behind() {
  local found rc=0 line
  found=$(stale_pins HEAD "$1") || rc=$?
  if [ "$rc" -ne 0 ]; then
    say error "Candidates: undecidable" "$(tr '\n' ' ' <<<"$found")"
    failed=1
  fi
  while IFS= read -r line; do
    [ -n "$line" ] || continue
    case "$line" in *"touch its sources"*) ;; *) continue ;; esac
    behind=$((behind + 1))
    release "$(component_workflow "${line%% *}")" "${line%% *}" -f force_release=true
  done <<<"$found"
}

main() {
  local all
  if [ -n "${RELEASE_SITTING:-}" ]; then
    say notice "Candidates: skipped" "release sitting active since ${RELEASE_SITTING}; reconcile skipped"
    exit 0
  fi
  git rev-parse HEAD >/dev/null
  all=$(pins)
  components_behind "$all"
  if [ "$behind" -gt 0 ]; then
    echo "${behind} component(s) are behind main; the chart follows their releases."
  elif chart_is_behind "$all"; then
    release "$CHART_WORKFLOW" "the operator chart"
  else
    echo "Every candidate is current with main."
  fi
  exit "$failed"
}

main "$@"
