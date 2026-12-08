#!/usr/bin/env bash
# The chart's bind right names no roles, so the operator could bind any ClusterRole.
set -euo pipefail
bash "$(dirname "$0")/../healthy-tree.sh" "$1"
cd "$1/operator"
sed -i '/resourceNames: \["kubemoot-fitness-fixtures", "view"\]/d' chart/kubemoot-operator/templates/fitness-fixtures-rbac.yaml
