#!/usr/bin/env bash
# The chart's fixtures ClusterRole grants Secrets.
set -euo pipefail
bash "$(dirname "$0")/../healthy-tree.sh" "$1"
cd "$1/operator"
sed -i 's|"configmaps", "pods"|"configmaps", "secrets"|' chart/kubemoot-operator/templates/fitness-fixtures-rbac.yaml
