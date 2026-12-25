#!/usr/bin/env bash
# Render tests for the installation's vector store: the CloudNativePG Cluster with pgvector, the
# KubemootConfig that points the operator at it (or at your own PostgreSQL), the network policy
# that lets only Kubemoot reach it, the PodMonitor, and the installation's default
# EmbeddingModel that the operator's own RAGSources resolve to. Needs helm and yq.
# Run from anywhere: operator/chart/test-vectorstore.sh
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
chart="$here/kubemoot-operator"
helm dependency build "$chart" >/dev/null

fail() { echo "FAIL: $*" >&2; exit 1; }
CNPG=(--api-versions postgresql.cnpg.io/v1/Cluster)
render() { helm template t "$chart" "$@"; }
cnpg() { render "${CNPG[@]}" --set kubemootConfig.vectorStore.cloudNativePG.enabled=true "$@"; }
# select <rendered> <yq filter>
q() { yq -N "$2" <<<"$1"; }
count() { q "$1" "select($2) | .kind" | grep -c . || true; }

# ---- off by default: nothing is rendered, nothing is configured ----
out="$(render "${CNPG[@]}")"
[ "$(count "$out" '.kind == "Cluster"')" = 0 ] || fail "a Cluster is rendered with cloudNativePG off"
[ "$(q "$out" 'select(.kind == "KubemootConfig") | .spec.vectorStore')" = "null" ] || fail "the KubemootConfig names a store nobody asked for"

# ---- on, but the cluster does not serve the API: nothing is rendered, and the notes say why ----
out="$(render --set kubemootConfig.vectorStore.cloudNativePG.enabled=true)"
[ "$(count "$out" '.kind == "Cluster"')" = 0 ] || fail "a Cluster is rendered without the postgresql.cnpg.io API"
[ "$(q "$out" 'select(.kind == "KubemootConfig") | .spec.vectorStore')" = "null" ] || fail "the KubemootConfig points at a store that was not rendered"

# ---- on, with the API ----
out="$(cnpg --namespace kubemoot)"
cluster="$(q "$out" 'select(.kind == "Cluster")')"
[ "$(q "$cluster" '.metadata.name')" = kubemoot-vectors ] || fail "the Cluster is not named kubemoot-vectors"
[ "$(q "$cluster" '.metadata.namespace')" = kubemoot ] || fail "the Cluster is not in the release namespace"
[ "$(q "$cluster" '.spec.enableSuperuserAccess')" = true ] || fail "the operator has no superuser Secret to read"
[ "$(q "$cluster" '.spec.enablePDB')" = false ] || fail "a single instance keeps a disruption budget that blocks every node drain"
q "$cluster" '.spec.postgresql.extensions[0].image.reference' | grep -q '^ghcr.io/cloudnative-pg/pgvector:.*@sha256:' || fail "the pgvector image is not pinned by digest"
q "$cluster" '.spec.imageName' | grep -q '@sha256:' || fail "the PostgreSQL image is not pinned by digest"
[ "$(q "$out" 'select(.kind == "KubemootConfig") | .spec.vectorStore.endpoint')" = "kubemoot-vectors-rw.kubemoot.svc:5432/vectors" ] || fail "the KubemootConfig does not point at the Cluster's read-write Service"
[ "$(q "$out" 'select(.kind == "KubemootConfig") | .spec.vectorStore.adminSecretRef.name')" = kubemoot-vectors-superuser ] || fail "the operator does not read CloudNativePG's superuser Secret"
[ "$(q "$out" 'select(.kind == "ConfigMap" and .metadata.name == "kubemoot-vectors-queries") | .data["queries.yaml"]' | grep -c vectorstore_schema)" -ge 1 ] || fail "the schema size query is missing"

out="$(cnpg --set kubemootConfig.vectorStore.cloudNativePG.instances=3 --set kubemootConfig.vectorStore.cloudNativePG.storage.size=50Gi --set kubemootConfig.vectorStore.cloudNativePG.name=pg)"
[ "$(q "$out" 'select(.kind == "Cluster") | .spec.instances')" = 3 ] || fail "instances are not honoured"
[ "$(q "$out" 'select(.kind == "Cluster") | .spec.enablePDB')" = null ] || fail "several instances lose CloudNativePG's disruption budget"
[ "$(q "$out" 'select(.kind == "Cluster") | .spec.storage.size')" = 50Gi ] || fail "the storage size is not honoured"
[ "$(q "$out" 'select(.kind == "KubemootConfig") | .spec.vectorStore.adminSecretRef.name')" = pg-superuser ] || fail "a renamed Cluster is not followed"

# ---- bring your own PostgreSQL ----
out="$(render --set kubemootConfig.vectorStore.endpoint=pg.db:5432/vectors --set kubemootConfig.vectorStore.sslMode=verify-full \
  --set kubemootConfig.vectorStore.adminSecretRef.name=adm --set kubemootConfig.vectorStore.adminSecretRef.namespace=ops)"
for want in 'endpoint pg.db:5432/vectors' 'sslMode verify-full' 'adminSecretRef.name adm' 'adminSecretRef.namespace ops'; do
  [ "$(q "$out" "select(.kind == \"KubemootConfig\") | .spec.vectorStore.${want% *}")" = "${want#* }" ] || fail "${want% *} does not reach the KubemootConfig"
done
err="$(render --set kubemootConfig.vectorStore.endpoint=pg.db 2>&1 || true)"
grep -q 'adminSecretRef.name is required' <<<"$err" || fail "an endpoint without an administrator Secret is accepted"

# ---- the operator pod carries the client label ----
out="$(render)"
[ "$(q "$out" 'select(.kind == "Deployment" and .metadata.labels["control-plane"] == "controller-manager") | .spec.template.metadata.labels["kubemoot.ai/vector-store-client"]')" = true ] || fail "the operator pod lacks kubemoot.ai/vector-store-client"

# ---- network policy: only Kubemoot reaches PostgreSQL ----
out="$(cnpg --set security.networkPolicies.enabled=true)"
policy="$(q "$out" 'select(.kind == "NetworkPolicy" and .metadata.name == "kubemoot-vectors-ingress")')"
[ -n "$policy" ] || fail "no ingress policy on the store"
[ "$(q "$policy" '.spec.podSelector.matchLabels["cnpg.io/cluster"]')" = kubemoot-vectors ] || fail "the policy does not select the Cluster's pods"
[ "$(q "$policy" '.spec.policyTypes[0]')" = Ingress ] || fail "the policy is not an ingress policy"
# Every rule that opens 5432 names where from: no rule without a from, and none from the whole cluster.
[ "$(q "$policy" '[.spec.ingress[] | select(has("from") | not)] | length')" = 0 ] || fail "a rule admits everyone"
sources="$(q "$policy" '.spec.ingress[] | select(.ports[].port == 5432) | .from[] | [.namespaceSelector // "none" | tostring, .podSelector // "none" | tostring] | join(" ")' | sort -u)"
grep -q 'kubemoot.ai/vector-store-client' <<<"$sources" || fail "the Kubemoot client label is not admitted"
[ "$(q "$policy" '[.spec.ingress[] | select(.ports[].port == 5432) | .from[]] | length')" = 4 ] || fail "PostgreSQL is admitted from other than Kubemoot's clients, its operator, CloudNativePG's operator and the Cluster's instances"
[ "$(q "$policy" '[.spec.ingress[] | select(.from[].namespaceSelector == {}) | .from[] | select(.podSelector.matchLabels["kubemoot.ai/vector-store-client"] != "true")] | length')" = 0 ] || fail "a rule admits every pod of every namespace"
[ "$(q "$policy" '.spec.ingress[] | select(.from[].namespaceSelector.matchLabels["kubernetes.io/metadata.name"] == "cnpg-system") | .ports | map(.port) | sort | join(",")')" = "5432,8000" ] || fail "CloudNativePG's operator is not admitted to the status and PostgreSQL ports"
[ "$(q "$policy" '[.spec.ingress[].ports[] | select(.port == 9187)] | length')" = 0 ] || fail "the metrics port is open without a scraper named"

out="$(cnpg --set security.networkPolicies.enabled=true --set security.networkPolicies.metricsScraper.namespace=monitoring --set security.networkPolicies.metricsScraper.podLabels.app=prometheus)"
policy="$(q "$out" 'select(.kind == "NetworkPolicy" and .metadata.name == "kubemoot-vectors-ingress")')"
[ "$(q "$policy" '[.spec.ingress[] | select(.ports[].port == 9187)] | length')" = 1 ] || fail "the metrics port is not opened to the scraper"
[ "$(q "$policy" '.spec.ingress[] | select(.ports[].port == 9187) | .from[0].namespaceSelector.matchLabels["kubernetes.io/metadata.name"]')" = monitoring ] || fail "the metrics port is open to another namespace than the scraper's"
[ "$(q "$policy" '[.spec.ingress[] | select(.ports[].port == 9187) | .ports[].port] | length')" = 1 ] || fail "the scraper reaches more than the metrics port"

# No policy with the flag off or ingress off; Cilium's node-probe policy follows the cilium setting.
out="$(cnpg --set security.networkPolicies.enabled=false)"
[ "$(count "$out" '.metadata.name == "kubemoot-vectors-ingress"')" = 0 ] || fail "a policy is rendered with networkPolicies off"
out="$(cnpg --set security.networkPolicies.enabled=true --set security.networkPolicies.ingress=false)"
[ "$(count "$out" '.metadata.name == "kubemoot-vectors-ingress"')" = 0 ] || fail "a policy is rendered with ingress off"
out="$(cnpg --set security.networkPolicies.enabled=true)"
[ "$(count "$out" '.kind == "CiliumNetworkPolicy"')" = 0 ] || fail "a CiliumNetworkPolicy is rendered without Cilium (auto)"
out="$(cnpg --api-versions cilium.io/v2/CiliumNetworkPolicy --set security.networkPolicies.enabled=true)"
[ "$(count "$out" '.kind == "CiliumNetworkPolicy" and .metadata.name == "kubemoot-vectors-node-probes"')" = 1 ] || fail "no node-probe policy with Cilium (auto)"
[ "$(q "$out" 'select(.kind == "CiliumNetworkPolicy") | .spec.ingress[].toPorts[].ports[].port')" = 8000 ] || fail "the Cilium policy opens more than the status port"
out="$(cnpg --api-versions cilium.io/v2/CiliumNetworkPolicy --set security.networkPolicies.enabled=true --set security.networkPolicies.cilium=off)"
[ "$(count "$out" '.kind == "CiliumNetworkPolicy"')" = 0 ] || fail "a CiliumNetworkPolicy is rendered with cilium off"

# ---- the PodMonitor ----
out="$(cnpg --api-versions monitoring.coreos.com/v1/PodMonitor)"
[ "$(q "$out" 'select(.kind == "PodMonitor" and .metadata.name == "t-kubemoot-operator-vectorstore") | .spec.selector.matchLabels["cnpg.io/cluster"]')" = kubemoot-vectors ] || fail "no PodMonitor for the Cluster"
[ "$(q "$out" 'select(.kind == "PodMonitor" and .metadata.name == "t-kubemoot-operator-vectorstore") | .spec.podMetricsEndpoints[0].port')" = metrics ] || fail "the PodMonitor does not scrape the metrics port"
out="$(render "${CNPG[@]}" --api-versions monitoring.coreos.com/v1/PodMonitor)"
[ "$(count "$out" '.metadata.name == "t-kubemoot-operator-vectorstore"')" = 0 ] || fail "a store PodMonitor is rendered without a store"

# ---- the installation's default embedding model ----
# The operator's own RAGSources (tool indexes, resumes) run in every namespace and name
# defaults.embeddingModel; the chart creates the EmbeddingModel they resolve to, in the release namespace.
out="$(render --namespace kubemoot-system)"
[ "$(count "$out" '.kind == "EmbeddingModel"')" = 1 ] || fail "no default EmbeddingModel is rendered"
[ "$(q "$out" 'select(.kind == "EmbeddingModel") | .metadata.name')" = nomic-embed ] || fail "the default EmbeddingModel is not named nomic-embed"
[ "$(q "$out" 'select(.kind == "EmbeddingModel") | .metadata.namespace')" = kubemoot-system ] || fail "the default EmbeddingModel is not in the release namespace"
[ "$(q "$out" 'select(.kind == "EmbeddingModel") | .spec.model')" = nomic-embed-text ] || fail "the default EmbeddingModel does not name nomic-embed-text"
[ "$(q "$out" 'select(.kind == "EmbeddingModel") | .spec.dimensions')" = 768 ] || fail "the default EmbeddingModel does not declare 768 dimensions"
[ "$(q "$out" 'select(.kind == "EmbeddingModel") | .spec.serverRef // "none"')" = none ] || fail "the default EmbeddingModel pins a server; the catalog binds one"
[ "$(q "$out" 'select(.kind == "KubemootConfig") | .spec.defaults.embeddingModel')" = nomic-embed ] || fail "defaults.embeddingModel does not name the default EmbeddingModel"
out="$(render --set kubemootConfig.defaultEmbeddingModel.name=house-embed --set kubemootConfig.defaultEmbeddingModel.model=bge-m3 --set kubemootConfig.defaultEmbeddingModel.dimensions=1024)"
[ "$(q "$out" 'select(.kind == "EmbeddingModel") | .metadata.name + " " + .spec.model + " " + (.spec.dimensions | tostring)')" = "house-embed bge-m3 1024" ] || fail "the default EmbeddingModel does not follow its values"
[ "$(q "$out" 'select(.kind == "KubemootConfig") | .spec.defaults.embeddingModel')" = house-embed ] || fail "defaults.embeddingModel does not follow the renamed default model"
out="$(render --set kubemootConfig.defaults.embeddingModel=own-embed --set kubemootConfig.defaultEmbeddingModel.create=false)"
[ "$(count "$out" '.kind == "EmbeddingModel"')" = 0 ] || fail "an EmbeddingModel is rendered with create=false"
[ "$(q "$out" 'select(.kind == "KubemootConfig") | .spec.defaults.embeddingModel')" = own-embed ] || fail "an explicit defaults.embeddingModel is not kept"
out="$(render --set kubemootConfig.create=false --set placementService.url=http://placement.example:8080)"
[ "$(count "$out" '.kind == "EmbeddingModel"')" = 0 ] || fail "a default EmbeddingModel is rendered without a KubemootConfig"

echo "vector store render tests passed"
