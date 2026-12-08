#!/usr/bin/env bash
# A ClusterRole is a fixture kind: a fixture could grant access cluster-wide.
set -euo pipefail
bash "$(dirname "$0")/../healthy-tree.sh" "$1"
cd "$1/operator"
sed -i 's|"ConfigMap":  "v1",|"ConfigMap":  "v1",\n\t"ClusterRole": "rbac.authorization.k8s.io/v1",|' pkg/fitnessscript/setup.go
