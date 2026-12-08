#!/usr/bin/env bash
# The chart has no fixtures ClusterRole.
set -euo pipefail
bash "$(dirname "$0")/../healthy-tree.sh" "$1"
cd "$1/operator"
rm chart/kubemoot-operator/templates/fitness-fixtures-rbac.yaml
