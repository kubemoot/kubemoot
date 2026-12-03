#!/usr/bin/env bash
# Rule: retrieval-no-crew-store
# ADL: NEVER [retrieval-no-crew-store] a CRD a crew writes (RAGSource, MCPGateway, Agent) has a field that names a vector store, its address, its credentials or its collection, unless the field is marked Deprecated and ignored
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: yq over operator/config/crd/bases (generated-matches-types keeps those files equal to the Go types).
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init retrieval-no-crew-store "${1:-}"
# Engine: yq over the generated CRDs, in spec only (status is what the operator wrote, never what a crew writes). A property name that is a store (vectorStore, distanceMetric, a store
# type or endpoint) fails anywhere in the three CRDs; a property named collection fails unless its description
# is marked Deprecated, the way a field kept only to be ignored is. A CRD that is missing fails.
crd_dir=operator/config/crd/bases
for kind in ragsources mcpgateways agents; do
  crd="${crd_dir}/kubemoot.ai_${kind}.yaml"
  if [ ! -s "${crd}" ]; then
    arch_fail "${crd} is missing or empty, so nothing can be checked"
    continue
  fi
  names="$(yq -r '.spec.versions[].schema.openAPIV3Schema.properties.spec | .. | select(tag == "!!map" and has("properties")) | .properties | to_entries[]
    | select((.key | test("^(vectorStore|vectorstore|vectorStoreType|vectorStoreEndpoint|distanceMetric)$"))
      or (.key == "collection" and ((.value.description // "") | test("Deprecated") | not))) | .key' "${crd}" 2>&1)" ||
    { arch_fail "${crd} is not readable YAML: ${names}"; continue; }
  while IFS= read -r name; do
    [ -n "${name}" ] && arch_fail "${crd} has the field '${name}': a crew would name a vector store, which only the installation does"
  done <<<"${names}"
done
arch_done
