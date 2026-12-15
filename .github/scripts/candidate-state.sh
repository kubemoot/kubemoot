#!/usr/bin/env bash
# What the release candidates say about the checked-out commit, read from the tags and never from an
# event: the newest candidate of every component, the chart's recorded sources and whether the chart
# candidate is behind. Sourced by reconcile-candidates.sh (which dispatches what is behind) and
# install-candidate.sh (which waits for what is behind); run in a checkout with every tag.
# It sources chart-image-pairing.sh and chart-sources.sh from its own directory.

_candidate_state_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=/dev/null
source "${_candidate_state_dir}/chart-image-pairing.sh"
# shellcheck source=/dev/null
source "${_candidate_state_dir}/chart-sources.sh"

CHART_PREFIX="operator-chart-v"
# shellcheck disable=SC2034 # read by the scripts that source this file
CHART_WORKFLOW="release-chart.yaml"
OPERATOR_VALUES="operator/chart/kubemoot-operator/values.yaml"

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
