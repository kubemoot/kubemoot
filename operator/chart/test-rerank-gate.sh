#!/usr/bin/env bash
# Render test for the reranking feature gate: off by default (the operator gets no rerank
# environment), and on it passes the model, candidates and RAGSource list. Needs helm and yq.
# Run from anywhere: operator/chart/test-rerank-gate.sh
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
chart="$here/kubemoot-operator"
helm dependency build "$chart" >/dev/null

fail() { echo "FAIL: $*" >&2; exit 1; }
render() { helm template k "$chart" --namespace km "$@"; }
env_of() { yq -N 'select(.kind == "Deployment" and .metadata.name == "k-kubemoot-operator") | .spec.template.spec.containers[0].env[] | .name + "=" + (.value // "(from secret)")' <<<"$1"; }

env_of "$(render)" | grep -q '^KUBEMOOT_RERANK' && fail "the rerank gate leaks into the operator environment by default"
env_of "$(render --set featureGates.rerank.model=m)" | grep -q '^KUBEMOOT_RERANK' && fail "a model alone turns the gate on"

op="$(env_of "$(render --set featureGates.rerank.enabled=true --set featureGates.rerank.model=BAAI/bge-reranker-v2-m3 --set featureGates.rerank.candidates=30 --set 'featureGates.rerank.ragSources={ns1/a,ns2/b}')")"
grep -q '^KUBEMOOT_RERANK_ENABLED=true$' <<<"$op" || fail "the gate is not passed on"
grep -q '^KUBEMOOT_RERANK_MODEL=BAAI/bge-reranker-v2-m3$' <<<"$op" || fail "the model is not passed on"
grep -q '^KUBEMOOT_RERANK_CANDIDATES=30$' <<<"$op" || fail "the candidates are not passed on"
grep -q '^KUBEMOOT_RERANK_RAG_SOURCES=ns1/a,ns2/b$' <<<"$op" || fail "the RAGSource list is not passed on"
for flags in "" "--set featureGates.rerank.enabled=true --set featureGates.rerank.model=m" "--api-versions=rbac.authorization.k8s.io/v1 --include-crds"; do
  # retiredCRDs is emptied: its default names the retired CRD on purpose.
  # shellcheck disable=SC2086
  render $flags --set retiredCRDs=null | grep -qi 'rerankmodel' && fail "a render ($flags) still mentions RerankModel"
done
echo "ok"
