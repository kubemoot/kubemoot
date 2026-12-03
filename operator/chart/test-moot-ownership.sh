#!/usr/bin/env bash
# Render tests for the cluster-scoped Moot that owns its namespace: the Moots the chart declares are
# cluster scoped (no namespace) and named for the namespace they adopt, the operator may create and delete
# the namespaces it owns, people get no cluster-wide grant on moots (the Moot list is the reports API's,
# filtered per namespace), and the "Moot owner" role grants get, update and delete on one Moot by name.
# Needs helm and yq. Run from anywhere: operator/chart/test-moot-ownership.sh
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
chart="$here/kubemoot-operator"
helm dependency build "$chart" >/dev/null

fail() { echo "FAIL: $*" >&2; exit 1; }
render() { helm template k "$chart" --namespace kubemoot "$@"; }
sel() { yq -N "select(.kind == \"$1\" and .metadata.name == \"$2\") | $3" <<<"$4"; }
servers=(--set 'modelServers[0].name=gpu' --set 'modelServers[0].type=ollama' --set 'modelServers[0].endpoint=http://ollama.gpu:11434')

# The scheduling crew's Moot: cluster scoped, named after its namespace, adopting what the chart creates.
out="$(render "${servers[@]}")"
[ "$(sel Moot kubemoot-scheduling '.metadata | has("namespace")' "$out")" = false ] || fail "a Moot is rendered with a namespace"
[ "$(sel Moot kubemoot-scheduling .spec.namespacePattern "$out")" = '*' ] || fail "the scheduling Moot's pattern is not *"
[ "$(sel Moot kubemoot-scheduling .spec.adoptNamespace "$out")" = true ] || fail "the scheduling Moot does not adopt its namespace"
[ -z "$(sel Moot moot .kind "$out")" ] || fail "a Moot named moot is rendered: the fixed name is gone"

# The release namespace's Moot is only rendered when asked, and is cluster scoped too.
[ -z "$(yq -N 'select(.kind == "Moot" and .metadata.name == "kubemoot") | .kind' <<<"$out")" ] || fail "the release Moot is rendered by default"
out="$(render --set moot.enabled=true)"
[ "$(sel Moot kubemoot '.metadata | has("namespace")' "$out")" = false ] || fail "the release Moot has a namespace"
[ "$(sel Moot kubemoot .spec.adoptNamespace "$out")" = true ] || fail "the release Moot does not adopt the release namespace"

# The operator creates and deletes the namespaces it owns, and writes Events for deleted Moots.
verbs="$(sel ClusterRole k-kubemoot-operator-manager '.rules[] | select(.resources | contains(["namespaces"])) | .verbs[]' "$(render)")"
for verb in create delete get list watch update patch; do
  grep -qx "$verb" <<<"$verbs" || fail "the operator may not $verb namespaces"
done

# People: the Moot list is the reports API's, which asks per namespace. No cluster-wide grant on moots.
out="$(render --set reportsAPI.enabled=true)"
door="$(sel ClusterRole k-kubemoot-operator-reports-api '.rules[] | select(.resources | contains(["moots"])) | .apiGroups[0] + " " + (.verbs | join(","))' "$out")"
[ "$door" = "reports.kubemoot.ai list" ] || fail "the reports door lacks the moots list, or grants more: '$door'"
[ -z "$(yq -N 'select(.kind == "ClusterRoleBinding") | select(.subjects[0].name == "system:authenticated") | .roleRef.name' <<<"$out" | grep -v reports-api || true)" ] \
  || fail "something besides the reports door is bound to every authenticated caller"
# The liaison reads Moots read-only, to find each namespace's door.
[ "$(sel ClusterRole k-kubemoot-operator-liaison '.rules[0].verbs | join(",")' "$(render --set liaison.enabled=true)")" = "get,list,watch" ] || fail "the liaison's Moot read is not read-only"

# No owner roles by default; one per named Moot, by resourceNames, bound only when subjects are given.
out="$(render)"
[ -z "$(yq -N 'select(.kind == "ClusterRole" and (.metadata.name | test("moot-owner"))) | .kind' <<<"$out")" ] || fail "an owner role is rendered by default"
out="$(render --set 'mootOwners[0].moot=pilot' --set 'mootOwners[1].moot=lab' \
  --set 'mootOwners[1].subjects[0].kind=Group' --set 'mootOwners[1].subjects[0].name=oidc:lab-owners' \
  --set 'mootOwners[1].subjects[0].apiGroup=rbac.authorization.k8s.io')"
[ "$(sel ClusterRole k-kubemoot-operator-moot-owner-pilot '.rules[0].resourceNames | join(",")' "$out")" = pilot ] || fail "pilot's owner role is not for pilot alone"
[ "$(sel ClusterRole k-kubemoot-operator-moot-owner-pilot '.rules[0].verbs | join(",")' "$out")" = "get,update,delete" ] || fail "owner verbs"
[ "$(sel ClusterRole k-kubemoot-operator-moot-owner-pilot '.rules | length' "$out")" = 1 ] || fail "the owner role grants more than one rule"
[ "$(sel ClusterRole k-kubemoot-operator-moot-owner-lab '.rules[0].resourceNames | join(",")' "$out")" = lab ] || fail "lab's owner role"
[ -z "$(sel ClusterRoleBinding k-kubemoot-operator-moot-owner-pilot .kind "$out")" ] || fail "pilot's role is bound with no subjects"
[ "$(sel ClusterRoleBinding k-kubemoot-operator-moot-owner-lab '.subjects[0].name' "$out")" = "oidc:lab-owners" ] || fail "lab's role is not bound to its group"
echo "ok"
