#!/usr/bin/env bash
# Render tests for the standalone Moot store: nothing by default; a ServiceAccount bound
# only to create tokenreviews, a callers ConfigMap, a Deployment and a Service when
# enabled; the hash key Secret is required; the data rule's strict defaults; a locked
# down pod. Needs helm and yq. Run from anywhere: operator/chart/test-moot-store.sh
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
chart="$here/kubemoot-operator"
helm dependency build "$chart" >/dev/null

fail() { echo "FAIL: $*" >&2; exit 1; }
render() { helm template kubemoot-operator "$chart" --namespace kubemoot "$@"; }
name=kubemoot-operator-moot-store
pick() { yq -N "select(.kind == \"$1\" and .metadata.name == \"$name\") | $2" <<<"$3"; }
# callers Q: the callers list the ConfigMap carries, queried with yq expression Q.
callers() {
  yq -N "select(.kind == \"ConfigMap\" and .metadata.name == \"$name-callers\") | .data[\"callers.json\"]" <<<"$out" | yq -p json -N "$1"
}
on=(--set mootStore.enabled=true --set mootStore.hashKey.existingSecret=moot-hash --set mootStore.namespace=moot-a)

# Off by default: nothing is rendered.
out="$(render)"
[ -z "$(yq -N "select(.metadata.name == \"$name\" or .metadata.name == \"$name-callers\") | .kind" <<<"$out")" ] || fail "rendered by default"

# Enabled without its key: the render refuses.
if render --set mootStore.enabled=true >/dev/null 2>&1; then fail "rendered without the hash key Secret"; fi

out="$(render "${on[@]}")"
c='.spec.template.spec.containers[0]'
env() { pick Deployment "$c.env[] | select(.name == \"$1\") | .value" "$out"; }
[ "$(pick Deployment .spec.replicas "$out")" = 1 ] || fail "replicas"
[ "$(pick Deployment "$c.image" "$out")" = "ghcr.io/kubemoot/moot-store:0.0.0" ] || fail "image ignores the global registry or tag"
[ "$(pick Deployment .spec.template.spec.serviceAccountName "$out")" = "$name" ] || fail "serviceAccountName"
[ "$(pick Deployment "$c.securityContext.readOnlyRootFilesystem" "$out")" = true ] || fail "root filesystem is writable"
[ "$(pick Deployment "$c.securityContext.allowPrivilegeEscalation" "$out")" = false ] || fail "privilege escalation"
[ "$(pick Deployment "$c.securityContext.capabilities.drop[0]" "$out")" = ALL ] || fail "capabilities not dropped"
[ "$(pick Deployment .spec.template.spec.securityContext.runAsNonRoot "$out")" = true ] || fail "runs as root"
[ "$(pick Deployment .spec.template.spec.securityContext.seccompProfile.type "$out")" = RuntimeDefault ] || fail "no seccomp profile"
[ "$(pick Deployment "$c.readinessProbe.httpGet.path" "$out")" = /readyz ] || fail "readiness path"
[ "$(pick Deployment "$c.livenessProbe.httpGet.path" "$out")" = /healthz ] || fail "liveness path"
[ "$(env MOOT_STORE_BACKEND)" = nats ] || fail "default backend is not nats"
[ "$(env MOOT_STORE_PEOPLE)" = false ] || fail "people data is not off by default"
[ "$(env MOOT_STORE_VECTOR_DIM)" = 768 ] || fail "vector dimension"
[ "$(env NATS_URL)" = "nats://nats.nats.svc.cluster.local:4222" ] || fail "NATS_URL"
[ -z "$(env MOOT_STORE_CONVERSATION_RETENTION)" ] || fail "conversation retention set by default"
[ "$(pick Deployment ".spec.template.spec.volumes[] | select(.name == \"hash-key\") | .secret.secretName" "$out")" = moot-hash ] || fail "hash key Secret not mounted"
[ "$(pick Service .spec.ports[0].port "$out")" = 8080 ] || fail "Service port"
# The door's public key, published by the operator, and the namespace its assertions name.
[ "$(env MOOT_STORE_NAMESPACE)" = moot-a ] || fail "the store does not know its Moot's namespace"
[ "$(pick Deployment ".spec.template.spec.volumes[] | select(.name == \"person-keys\") | .configMap.name" "$out")" = kubemoot-person-key-moot-a ] || fail "person key ConfigMap not mounted"
[ "$(pick Deployment "$c.volumeMounts[] | select(.name == \"person-keys\") | .mountPath" "$out")" = /etc/moot-store/person-keys ] || fail "person keys mount path"
[ "$(callers '.callers | length')" = 1 ] || fail "the operator is the one default caller"
[ "$(callers '.callers[0].component')" = operator ] || fail "the default caller is not the operator"

# The one permission: create tokenreviews.
role="$(yq -N "select(.kind == \"ClusterRole\" and .metadata.name == \"$name\")" <<<"$out")"
[ "$(yq -N '.rules | length' <<<"$role")" = 1 ] || fail "the role has more than one rule"
[ "$(yq -N '.rules[0].resources[0]' <<<"$role")" = tokenreviews ] || fail "the role is not for tokenreviews"
[ "$(yq -N '.rules[0].verbs | join(",")' <<<"$role")" = create ] || fail "the role does more than create"
[ "$(pick ClusterRoleBinding '.subjects[0].name' "$out")" = "$name" ] || fail "binding subject"

# Settings and callers flow through.
out="$(render "${on[@]}" --set mootStore.people=true --set mootStore.conversationRetention=720h --set mootStore.maxFacts=99 \
  --set 'mootStore.callers[0].namespace=moot-a' --set 'mootStore.callers[0].serviceAccount=pilot' \
  --set 'mootStore.callers[0].component=agent-runtime' --set 'mootStore.callers[0].crew=pilot')"
[ "$(env MOOT_STORE_PEOPLE)" = true ] || fail "people not set"
[ "$(env MOOT_STORE_CONVERSATION_RETENTION)" = 720h ] || fail "conversation retention"
[ "$(env MOOT_STORE_MAX_FACTS)" = 99 ] || fail "max facts"
[ "$(callers '.callers[0].crew')" = pilot ] || fail "callers not rendered"
[ "$(callers '.callers[0].component')" = agent-runtime ] || fail "caller component"
[ "$(callers '.callers | length')" = 2 ] || fail "the operator is added next to the installer's callers"

# An installer who lists the operator already is not listed twice.
out="$(render "${on[@]}" --set 'mootStore.callers[0].namespace=kubemoot' --set 'mootStore.callers[0].serviceAccount=kubemoot-operator' \
  --set 'mootStore.callers[0].component=operator')"
[ "$(callers '.callers | length')" = 1 ] || fail "the operator is listed twice"

# The operator learns the store's address, and gets a token for it, only when a store is enabled.
opdep() { yq -N "select(.kind == \"Deployment\" and .metadata.name == \"kubemoot-operator\") | $1" <<<"$2"; }
[ "$(opdep '.spec.template.spec.containers[0].env[] | select(.name == "MOOT_STORE_NAMESPACE") | .value' "$(render "${on[@]}")")" = moot-a ] || fail "the operator does not know the store"
[ "$(opdep '.spec.template.spec.volumes[] | select(.name == "moot-store-token") | .projected.sources[0].serviceAccountToken.audience' "$(render "${on[@]}")")" = kubemoot-moot-store ] || fail "the operator has no store token"
[ -z "$(opdep '.spec.template.spec.containers[0].env[] | select(.name == "MOOT_STORE_URL") | .value' "$(render)")" ] || fail "the operator knows a store that is not enabled"

# The NATS credential is the one the operator mints for the Moot's namespace, bound by default.
out="$(render "${on[@]}")"
[ "$(pick Deployment "$c.env[] | select(.name == \"NATS_CREDS_FILE\") | .value" "$out")" = /etc/kubemoot/nats-conn/auth/nats.creds ] || fail "NATS_CREDS_FILE"
[ "$(pick Deployment '.spec.template.spec.volumes[] | select(.name == "nats-conn-auth") | .secret.secretName' "$out")" = nats.s.moot-a ] || fail "the store does not mount the credential the operator mints"
[ "$(env NATS_INBOX_PREFIX)" = _INBOX._moot._store ] || fail "the store's reply prefix"
out="$(render "${on[@]}" --set mootStore.nats.credsSecret=nats-creds)"
[ "$(pick Deployment '.spec.template.spec.volumes[] | select(.name == "nats-conn-auth") | .secret.secretName' "$out")" = nats-creds ] || fail "an explicit creds Secret wins"
[ -z "$(pick Deployment "$c.env[] | select(.name == \"NATS_USER\") | .name" "$out")" ] || fail "a user and password next to a creds file"
if helm template t "$chart" --set mootStore.enabled=true --set mootStore.hashKey.existingSecret=h >/dev/null 2>&1; then fail "enabled without a namespace rendered"; fi
echo "ok: moot store chart"
