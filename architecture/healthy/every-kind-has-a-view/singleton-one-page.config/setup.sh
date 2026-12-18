#!/usr/bin/env bash
# The KubemootConfig singleton, whose one page under config is its list and detail page.
# The tree is the healthy base plus this one change; a kind's CRD and its pages are several files, so the change is a script.
set -euo pipefail
root="$1"
cp -R "$(dirname "$0")/../../../healthy/every-kind-has-a-view/base/." "${root}/"
mkdir -p "$(dirname "${root}/dashboard/src/routes/config/+page.svelte")"
cat > "${root}/dashboard/src/routes/config/+page.svelte" <<'TREE0'
<h1>Config</h1>
TREE0
mkdir -p "$(dirname "${root}/operator/config/crd/bases/kubemoot.ai_kubemootconfigs.yaml")"
cat > "${root}/operator/config/crd/bases/kubemoot.ai_kubemootconfigs.yaml" <<'TREE1'
apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata:
  name: kubemootconfigs.kubemoot.ai
spec:
  group: kubemoot.ai
  names:
    kind: KubemootConfig
    plural: kubemootconfigs
  scope: Cluster
TREE1
