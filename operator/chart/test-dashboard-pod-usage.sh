#!/usr/bin/env bash
# The Agent Pod Memory and Agent Pod CPU panels read each pod's own series
# (container="" and image=""). Under gVisor the per-container memory series read 0 and
# there are no per-container CPU series; container="" alone adds the pause container and
# counts a pod twice, and without pod!="" the node's own cgroups match too. Needs jq. Run from anywhere: operator/chart/test-dashboard-pod-usage.sh
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
board="$here/kubemoot-operator/dashboards/kubemoot-overview.json"
fail() { echo "FAIL: $*" >&2; exit 1; }
selector='{namespace=~"$namespace", pod=~"$pod", pod!="", container="", image=""}'
exprs() {
  local title="$1"
  jq -r --arg title "$title" '.. | objects | select(.title? == $title) | .targets[].expr' "$board"
}
expect() {
  local title="$1" want="$2" got
  got="$(exprs "$title")"
  [[ "$got" = "$want" ]] || fail "panel '$title' must read the pod's series: got '$got', want '$want'"
}
expect "Agent Pod Memory" "sum by (namespace, pod) (container_memory_working_set_bytes$selector)"
expect "Agent Pod CPU" "sum by (namespace, pod) (rate(container_cpu_usage_seconds_total${selector}[5m]))"
echo "PASS: dashboard pod usage"
