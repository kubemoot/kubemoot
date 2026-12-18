#!/usr/bin/env bash
# The MCP server report, found under the renamed route mcpreports, with its pages.
# The tree is the healthy base plus this one change; a kind's CRD and its pages are several files, so the change is a script.
set -euo pipefail
root="$1"
cp -R "$(dirname "$0")/../../../healthy/every-kind-has-a-view/base/." "${root}/"
mkdir -p "$(dirname "${root}/dashboard/src/routes/mcpreports/+page.svelte")"
cat > "${root}/dashboard/src/routes/mcpreports/+page.svelte" <<'TREE0'
<h1>Reports</h1>
TREE0
mkdir -p "$(dirname "${root}/dashboard/src/routes/mcpreports/[name]/+page.svelte")"
cat > "${root}/dashboard/src/routes/mcpreports/[name]/+page.svelte" <<'TREE1'
<h1>Reports</h1>
TREE1
mkdir -p "$(dirname "${root}/operator/config/crd/bases/kubemoot.ai_mcpserverreports.yaml")"
cat > "${root}/operator/config/crd/bases/kubemoot.ai_mcpserverreports.yaml" <<'TREE2'
apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata:
  name: mcpserverreports.kubemoot.ai
spec:
  group: kubemoot.ai
  names:
    kind: MCPServerReport
    plural: mcpserverreports
  scope: Namespaced
TREE2
