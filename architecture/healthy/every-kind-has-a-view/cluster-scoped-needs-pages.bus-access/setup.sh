#!/usr/bin/env bash
# A cluster-scoped kind, BusAccess, with its list and detail pages: it needs both, as a namespaced kind does.
# The tree is the healthy base plus this one change; a kind's CRD and its pages are several files, so the change is a script.
set -euo pipefail
root="$1"
cp -R "$(dirname "$0")/../../../healthy/every-kind-has-a-view/base/." "${root}/"
mkdir -p "$(dirname "${root}/dashboard/src/routes/busaccesses/+page.svelte")"
cat > "${root}/dashboard/src/routes/busaccesses/+page.svelte" <<'TREE0'
<h1>Bus accesses</h1>
TREE0
mkdir -p "$(dirname "${root}/dashboard/src/routes/busaccesses/[name]/+page.svelte")"
cat > "${root}/dashboard/src/routes/busaccesses/[name]/+page.svelte" <<'TREE1'
<h1>Bus accesses</h1>
TREE1
mkdir -p "$(dirname "${root}/operator/config/crd/bases/kubemoot.ai_busaccesses.yaml")"
cat > "${root}/operator/config/crd/bases/kubemoot.ai_busaccesses.yaml" <<'TREE2'
apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata:
  name: busaccesses.kubemoot.ai
spec:
  group: kubemoot.ai
  names:
    kind: BusAccess
    plural: busaccesses
  scope: Cluster
TREE2
