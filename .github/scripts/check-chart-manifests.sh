#!/usr/bin/env bash
# Mirrors SonarQube's Kubernetes rules on the rendered charts, so a finding fails the pull
# request instead of a Staging run:
#   kubernetes:S6867  RBAC rules with a wildcard in verbs, resources or apiGroups
#   kubernetes:S6870  containers without resource limits
#   kubernetes:S6897  containers without resource requests
#
# Usage: check-chart-manifests.sh [RENDERED.yaml ...]
# With no argument it renders, with helm, exactly these charts and value variants (SCOPE):
#   operator/chart/kubemoot-operator    defaults, and quickstart/operator-values.yaml
#   dashboard/charts/kubemoot-dashboard defaults, auth.anonymousReadOnly=true (adds the
#                                       dashboard ClusterRole rules), workshop.enabled=true
#   vllm/charts/kubemoot-vllm           examples/two-models.yaml
# A new chart, or a new value toggle that adds RBAC or workloads, must be added to the
# render_and_check list at the bottom, or the check does not see it.
#
# Exceptions: check-chart-manifests.exceptions in this directory (override: CHECK_EXCEPTIONS),
# one line per accepted finding as "kind/name|rule|reason", for example
# "ClusterRole/x|S6867|why". An unlisted finding fails; an entry that matches no finding fails
# too, so a fixed finding cannot leave a stale exception. With file arguments no exception file
# is read unless CHECK_EXCEPTIONS is set.
#
# Exit status: 0 clean, 1 findings or stale exceptions, 64 a tool, parse, render or file error,
# or a manifest holding no workload at all (a failed render must not read as clean).
# Tested by test-check-chart-manifests.sh. Needs yq (v4), jq and, to render, helm.
set -euo pipefail

for tool in yq jq; do command -v "$tool" >/dev/null || { echo "$tool is required" >&2; exit 64; }; done

here="$(cd "$(dirname "$0")" && pwd)"
declare -A accepted=() used=()

load_exceptions() { # load_exceptions FILE: fill accepted["kind/name|rule"]=line
  local line key
  [ -f "$1" ] || { echo "exception file not found: $1" >&2; exit 64; }
  while IFS= read -r line || [ -n "$line" ]; do
    case "$line" in '' | '#'*) continue ;; esac
    key="$(cut -d'|' -f1,2 <<<"$line")"
    [ -n "$key" ] && [ "$key" != "$line" ] || { echo "bad exception line: ${line}" >&2; exit 64; }
    accepted["$key"]="$line"
  done <"$1"
}

# findings FILE: one "kind/name|rule|message" line per finding. Returns 64 when FILE cannot be
# parsed or holds no workload document.
findings() {
  local json
  json="$(yq eval-all -o=json '.' "$1" 2>&1)" || { echo "cannot parse $1: ${json}" >&2; return 64; }
  jq -rs '
    def pod: .spec.template.spec // .spec.jobTemplate.spec.template.spec // .spec;
    def empty_map: . == null or length == 0;
    def workload: .kind | IN("Deployment", "StatefulSet", "DaemonSet", "Job", "CronJob", "ReplicaSet", "Pod");
    [.[] | select(. != null and .kind != null)] as $docs |
    if ($docs | map(select(workload)) | length) == 0 then error("no workload document") else
    $docs[] | "\(.kind)/\(.metadata.name // "")" as $id |
    (
      select(.kind == "Role" or .kind == "ClusterRole") | .rules[]?
      | select([.verbs[]?, .resources[]?, .apiGroups[]?] | any(. == "*"))
      | "\($id)|S6867|RBAC rule with a wildcard"
    ),
    (
      select(workload) | pod | (.containers[]?, .initContainers[]?) | . as $c
      | (select(.resources.limits | empty_map) | "\($id)|S6870|container \($c.name): no resource limits"),
        (select(.resources.requests | empty_map) | "\($id)|S6897|container \($c.name): no resource requests")
    ) end' <<<"$json" 2>&1 || { echo "cannot analyze $1 (no workload document or bad manifest)" >&2; return 64; }
}

# check_file FILE LABEL: report unaccepted findings. Returns 1 on findings; exits 64 on a tool error.
check_file() {
  local out line key rc=0 bad=0
  out="$(findings "$1")" || rc=$?
  [ "$rc" -eq 0 ] || exit 64
  while IFS= read -r line; do
    [ -n "$line" ] || continue
    key="$(cut -d'|' -f1,2 <<<"$line")"
    if [ -n "${accepted[$key]+x}" ]; then
      used["$key"]=1
      continue
    fi
    echo "$2: ${key%%|*}: $(cut -d'|' -f3 <<<"$line") (${key#*|})"
    bad=1
  done < <(printf '%s\n' "$out" | sort -u)
  return "$bad"
}

report_stale() {
  local key bad=0
  for key in "${!accepted[@]}"; do
    [ -n "${used[$key]+x}" ] && continue
    echo "stale exception, it matches no finding: ${accepted[$key]}"
    bad=1
  done
  return "$bad"
}

status=0
if [ "$#" -gt 0 ]; then
  [ -z "${CHECK_EXCEPTIONS:-}" ] || load_exceptions "$CHECK_EXCEPTIONS"
  for f in "$@"; do check_file "$f" "$f" || status=1; done
  report_stale || status=1
  exit "$status"
fi

command -v helm >/dev/null || { echo "helm is required to render the charts" >&2; exit 64; }
load_exceptions "${CHECK_EXCEPTIONS:-${here}/check-chart-manifests.exceptions}"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
helm dependency build operator/chart/kubemoot-operator >/dev/null || exit 64
render_and_check() { # render_and_check CHART [helm args...]
  local chart="$1"
  shift
  helm template check "$chart" "$@" >"$work/rendered.yaml" || { echo "helm template failed: $chart $*" >&2; exit 64; }
  check_file "$work/rendered.yaml" "$chart $*" || status=1
}
render_and_check operator/chart/kubemoot-operator
render_and_check operator/chart/kubemoot-operator -f quickstart/operator-values.yaml
render_and_check dashboard/charts/kubemoot-dashboard
render_and_check dashboard/charts/kubemoot-dashboard --set auth.anonymousReadOnly=true
render_and_check dashboard/charts/kubemoot-dashboard --set workshop.enabled=true
render_and_check vllm/charts/kubemoot-vllm -f vllm/charts/kubemoot-vllm/examples/two-models.yaml
report_stale || status=1
exit "$status"
