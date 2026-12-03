#!/usr/bin/env bash
# Render tests for the Moot store's install-wide settings. The chart renders no store: the operator
# runs one per Moot, in the Moot's namespace, from the settings it is given here. Nothing names a
# namespace or a caller. Needs helm and yq. Run from anywhere: operator/chart/test-moot-store.sh
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
chart="$here/kubemoot-operator"
helm dependency build "$chart" >/dev/null

fail() { echo "FAIL: $*" >&2; exit 1; }
render() { helm template kubemoot-operator "$chart" --namespace kubemoot "$@"; }
opdep() { yq -N "select(.kind == \"Deployment\" and .metadata.name == \"kubemoot-operator\") | $1" <<<"$2"; }
openv() { opdep ".spec.template.spec.containers[0].env[] | select(.name == \"$1\") | .value" "$2"; }

out="$(render)"

# The chart renders no store of its own: not a Deployment, a Service, a ConfigMap of callers or RBAC.
[ -z "$(yq -N 'select(.metadata.name == "kubemoot-operator-moot-store" or .metadata.name == "kubemoot-operator-moot-store-callers") | .kind' <<<"$out")" ] \
  || fail "the chart renders a store: the operator runs one per Moot"

# The settings that were per namespace are gone, so no values file can still set them.
for removed in enabled namespace callers hashKey; do
  [ "$(yq ".mootStore | has(\"$removed\")" "$chart/values.yaml")" = false ] || fail "mootStore.$removed is still a value"
done

# The operator learns the image and the shared settings, and gets a token for the stores.
[ "$(openv KUBEMOOT_MOOT_STORE_IMAGE "$out")" = "ghcr.io/kubemoot/moot-store:0.0.0" ] || fail "image ignores the global registry or tag"
[ "$(openv KUBEMOOT_MOOT_STORE_REPLICAS "$out")" = 1 ] || fail "replicas"
[ "$(openv KUBEMOOT_MOOT_STORE_RESOURCES "$out" | yq -p json '.limits.memory')" = 256Mi ] || fail "resources"
settings="$(openv KUBEMOOT_MOOT_STORE_SETTINGS "$out")"
[ "$(yq -p json '.MOOT_STORE_BACKEND' <<<"$settings")" = nats ] || fail "default backend is not nats"
[ "$(yq -p json '.MOOT_STORE_VECTOR_DIM' <<<"$settings")" = 768 ] || fail "vector dimension"
[ "$(yq -p json '.MOOT_STORE_FACT_TTL' <<<"$settings")" = 8760h ] || fail "fact time to live"
[ "$(yq -p json 'has("MOOT_STORE_CONVERSATION_RETENTION")' <<<"$settings")" = false ] || fail "conversation retention set by default"
# People data is a Moot's own choice (spec.memory.personScope), never an install-wide switch.
[ "$(yq -p json 'has("MOOT_STORE_PEOPLE")' <<<"$settings")" = false ] || fail "an install-wide people switch"
[ "$(yq -p json 'has("MOOT_STORE_NAMESPACE")' <<<"$settings")" = false ] || fail "an install-wide namespace"
[ "$(opdep '.spec.template.spec.volumes[] | select(.name == "moot-store-token") | .projected.sources[0].serviceAccountToken.audience' "$out")" = kubemoot-moot-store ] || fail "the operator has no store token"
[ "$(opdep '.spec.template.spec.containers[0].volumeMounts[] | select(.name == "moot-store-token") | .mountPath' "$out")" = /var/run/secrets/kubemoot-moot-store ] || fail "the token is not mounted where the client reads it"
[ "$(opdep '.spec.template.spec.containers[0].env[] | select(.name == "KUBEMOOT_OPERATOR_SERVICE_ACCOUNT") | .valueFrom.fieldRef.fieldPath' "$out")" = spec.serviceAccountName ] || fail "the operator does not tell the stores which ServiceAccount it is"
[ -z "$(openv MOOT_STORE_URL "$out")" ] && [ -z "$(openv MOOT_STORE_NAMESPACE "$out")" ] || fail "the operator is told one store's address"

# The settings flow through.
out="$(render --set mootStore.conversationRetention=720h --set mootStore.maxFacts=99 --set mootStore.replicaCount=2 \
  --set 'mootStore.nodeSelector.disk=ssd' --set mootStore.image=custom-store:9)"
settings="$(openv KUBEMOOT_MOOT_STORE_SETTINGS "$out")"
[ "$(yq -p json '.MOOT_STORE_CONVERSATION_RETENTION' <<<"$settings")" = 720h ] || fail "conversation retention"
[ "$(yq -p json '.MOOT_STORE_MAX_FACTS' <<<"$settings")" = 99 ] || fail "max facts"
[ "$(openv KUBEMOOT_MOOT_STORE_REPLICAS "$out")" = 2 ] || fail "replicas not set"
[ "$(openv KUBEMOOT_MOOT_STORE_NODE_SELECTOR "$out" | yq -p json '.disk')" = ssd ] || fail "node selector"
[ "$(openv KUBEMOOT_MOOT_STORE_IMAGE "$out")" = "ghcr.io/kubemoot/custom-store:9" ] || fail "image override"

# The operator may create the default Moot, and make the objects each Moot's store is made of.
rules="$(yq -N 'select(.kind == "ClusterRole" and (.metadata.name | test("-manager$"))) | .rules' <<<"$out")"
[ "$(yq '[.[] | select(.resources[] == "moots") | .verbs[] | select(. == "create")] | length' <<<"$rules")" -ge 1 ] \
  || fail "the operator cannot create a Moot, so a crew in a namespace with none gets no default Moot"

echo "ok: moot store chart"
