#!/usr/bin/env bash
# Mirrors SonarQube's Kubernetes rules on the rendered charts, so a finding fails the pull
# request instead of a Staging run:
#   kubernetes:S6867  RBAC rules with a wildcard in verbs, resources or apiGroups
#   kubernetes:S6870  containers without resource limits
#   kubernetes:S6897  containers without resource requests
# Usage: check-chart-manifests.sh [RENDERED.yaml ...]   with no argument, renders every chart
# (operator with defaults and the quickstart values, dashboard, vllm with its example) with helm.
# Exit status: 0 clean, 1 findings (one "KIND/NAME: message" line each), 64 usage or tool error.
# Tested by test-check-chart-manifests.sh. Needs yq (v4), jq and, to render, helm.
set -euo pipefail

for tool in yq jq; do command -v "$tool" >/dev/null || { echo "$tool is required" >&2; exit 64; }; done

# findings FILE: print one line per finding in the rendered multi-document manifest.
findings() {
  yq eval-all -o=json '.' "$1" | jq -rs '
    def pod: .spec.template.spec // .spec.jobTemplate.spec.template.spec // .spec;
    def empty_map: . == null or length == 0;
    .[] | select(. != null and .kind != null) | . as $o | "\(.kind)/\(.metadata.name // "")" as $id |
    (
      select(.kind == "Role" or .kind == "ClusterRole") | .rules[]?
      | select([.verbs[]?, .resources[]?, .apiGroups[]?] | any(. == "*"))
      | "\($id): RBAC rule with a wildcard (S6867)"
    ),
    (
      select(.kind | IN("Deployment", "StatefulSet", "DaemonSet", "Job", "CronJob", "ReplicaSet", "Pod"))
      | pod | (.containers[]?, .initContainers[]?)
      | . as $c
      | (select(.resources.limits | empty_map) | "\($id) container \($c.name): no resource limits (S6870)"),
        (select(.resources.requests | empty_map) | "\($id) container \($c.name): no resource requests (S6897)")
    )'
}

check_file() {
  local out
  out="$(findings "$1")"
  [ -z "$out" ] && return 0
  printf '%s\n' "$out" | sort -u | sed "s|^|$2: |"
  return 1
}

status=0
if [ "$#" -gt 0 ]; then
  for f in "$@"; do check_file "$f" "$f" || status=1; done
  exit "$status"
fi

command -v helm >/dev/null || { echo "helm is required to render the charts" >&2; exit 64; }
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
helm dependency build operator/chart/kubemoot-operator >/dev/null
render_and_check() { # render_and_check CHART [helm args...]
  local chart="$1"
  shift
  helm template check "$chart" "$@" >"$work/rendered.yaml"
  check_file "$work/rendered.yaml" "$chart $*" || status=1
}
render_and_check operator/chart/kubemoot-operator
render_and_check operator/chart/kubemoot-operator -f quickstart/operator-values.yaml
render_and_check dashboard/charts/kubemoot-dashboard
render_and_check vllm/charts/kubemoot-vllm -f vllm/charts/kubemoot-vllm/examples/two-models.yaml
exit "$status"
