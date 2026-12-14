#!/usr/bin/env bash
# The operator chart is in the tree and does not render: its template fails. No rendered.yaml records a render.
set -euo pipefail
root="$1"
mkdir -p "${root}/operator/chart/kubemoot-operator/templates"
cat >"${root}/operator/chart/kubemoot-operator/Chart.yaml" <<'YAML'
apiVersion: v2
name: kubemoot-operator
version: 0.0.0
YAML
printf '%s\n' '{{ fail "this chart does not render" }}' >"${root}/operator/chart/kubemoot-operator/templates/broken.yaml"
