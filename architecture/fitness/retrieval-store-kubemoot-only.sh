#!/usr/bin/env bash
# Rule: retrieval-store-kubemoot-only
# ADL: NEVER [retrieval-store-kubemoot-only] a rendered policy of the chart opens the vector store's PostgreSQL port to anything but pods labelled kubemoot.ai/vector-store-client, the Kubemoot operator, CloudNativePG's operator and the store's own instances
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: helm template, yq and jq (lib/store-policy.jq).
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init retrieval-store-kubemoot-only "${1:-}"
# Engine: helm renders the chart (or a recorded render, rendered.yaml in the root, which is how the violation fixtures
# run offline), and jq (lib/store-policy.jq) reads the policies. With neither a chart nor a render there is nothing to
# check, which is a failure; a render with no policy on the store's pods is a failure too, because the rule would hold
# vacuously.
chart=operator/chart/kubemoot-operator
render="$(mktemp)"
trap 'rm -f "${render}"' EXIT
if [ -s rendered.yaml ]; then
  cp rendered.yaml "${render}"
elif [ -d "${chart}" ]; then
  helm dependency build "${chart}" >/dev/null 2>&1 || arch_fail "helm could not build the chart's dependencies"
  helm template check "${chart}" --api-versions postgresql.cnpg.io/v1/Cluster --api-versions cilium.io/v2/CiliumNetworkPolicy \
    --set kubemootConfig.vectorStore.cloudNativePG.enabled=true --set security.networkPolicies.enabled=true \
    --set security.networkPolicies.cilium=on --set security.networkPolicies.metricsScraper.namespace=monitoring >"${render}" ||
    arch_fail "helm could not render the chart with the vector store and its network policies on"
else
  arch_fail "neither ${chart} nor a rendered.yaml is here, so nothing can be checked"
fi
if [ "${FAILURES}" -eq 0 ]; then
  objects="$(yq -o=json -I=0 '.' "${render}" 2>&1 | jq -s '.' 2>&1)" || arch_fail "the render is not readable YAML: ${objects}"
fi
if [ "${FAILURES}" -eq 0 ]; then
  guarded="$(jq -r '[.[] | select(.kind == "NetworkPolicy" or .kind == "CiliumNetworkPolicy")
    | select((.spec.podSelector // .spec.endpointSelector // {}) | (.matchLabels // {}) | has("cnpg.io/cluster"))] | length' <<<"${objects}")"
  [ "${guarded}" -gt 0 ] || arch_fail "the render has no policy on the vector store's pods (cnpg.io/cluster), so the store is open to every pod"
  bad="$(jq -r -f "${ARCH_DIR}/fitness/lib/store-policy.jq" <<<"${objects}")" || arch_fail "the policy check failed (jq said the above)"
  while IFS= read -r line; do
    [ -n "${line}" ] && arch_fail "${line}"
  done <<<"${bad:-}"
fi
arch_done
