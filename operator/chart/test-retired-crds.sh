#!/usr/bin/env bash
# Render tests for the retired CRDs hook: a post-install and post-upgrade Job with its own
# ServiceAccount and a ClusterRole limited by resourceNames to exactly the listed CRDs, no wildcard,
# a hardened pod with limits, nothing rendered for an empty list, and a refusal of a CRD outside the
# kubemoot.ai group. Needs helm and yq. Run from anywhere: operator/chart/test-retired-crds.sh
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
chart="$here/kubemoot-operator"
helm dependency build "$chart" >/dev/null

fail() { echo "FAIL: $*" >&2; exit 1; }
render() { helm template k "$chart" --namespace km "$@"; }
# helm template has no cluster, so the hook renders for a CRD only when retiredCRDsPresent names it.
hooks() { yq -N 'select(.metadata.annotations."helm.sh/hook" == "post-install,post-upgrade") | .kind' | grep -c . || true; }
[ "$(render | hooks)" = 0 ] || fail "a fresh install (no listed CRD on the cluster) renders hook objects"
[ "$(render --set 'retiredCRDs=null' --set 'retiredCRDsPresent={}' | hooks)" = 0 ] || fail "an empty list renders hook objects"
present=(--set 'retiredCRDsPresent={agentpolicies.kubemoot.ai,modelgroups.kubemoot.ai,rerankmodels.kubemoot.ai}')
hook() { yq -N "select(.metadata.annotations.\"helm.sh/hook\" == \"post-install,post-upgrade\" and .kind == \"$2\")" <<<"$1"; }

out="$(render "${present[@]}")"
for kind in ServiceAccount ClusterRole ClusterRoleBinding Job; do
  [ "$(hook "$out" "$kind" | yq -N '.kind' | grep -c .)" = 1 ] || fail "no single $kind hook by default"
done
role="$(hook "$out" ClusterRole)"
[ "$(yq -N '.rules[0].resourceNames | join(",")' <<<"$role")" = "agentpolicies.kubemoot.ai,modelgroups.kubemoot.ai,rerankmodels.kubemoot.ai" ] || fail "resourceNames is not the default list"
[ "$(yq -N '.rules[1].resources | join(",")' <<<"$role")" = "agentpolicies,modelgroups,rerankmodels" ] || fail "the listed kinds are not the retired plurals"
[ "$(yq -N '.rules[1].verbs | join(",")' <<<"$role")" = "list" ] || fail "the kinds are read for more than list"
grep -q '\*' <<<"$role" && fail "the role has a wildcard"
job="$(hook "$out" Job)"
[ "$(yq -N '.metadata.annotations."helm.sh/hook-delete-policy"' <<<"$job")" = "before-hook-creation,hook-succeeded" ] || fail "hook delete policy"
[ "$(yq -N '.spec.template.spec.securityContext.runAsNonRoot' <<<"$job")" = true ] || fail "the Job may run as root"
[ "$(yq -N '.spec.template.spec.containers[0].resources.limits.memory' <<<"$job")" != null ] || fail "no resource limits"
yq -N '.spec.template.spec.containers[0].image' <<<"$job" | grep -q 'test-runner' || fail "not the chart's kubectl image"

out="$(render --set 'retiredCRDs={a.kubemoot.ai,b.kubemoot.ai}' --set 'retiredCRDsPresent={a.kubemoot.ai,b.kubemoot.ai}')"
[ "$(hook "$out" ClusterRole | yq -N '.rules[0].resourceNames | join(",")')" = "a.kubemoot.ai,b.kubemoot.ai" ] || fail "resourceNames is not exactly the list"

[ "$(render --set 'retiredCRDs=null' --set 'retiredCRDsPresent={rerankmodels.kubemoot.ai}' | hooks)" = 0 ] \
  || fail "an empty list still renders hook objects"
render --set 'retiredCRDs={crews.example.com}' >/dev/null 2>&1 && fail "a CRD outside kubemoot.ai is accepted"
echo "ok"
