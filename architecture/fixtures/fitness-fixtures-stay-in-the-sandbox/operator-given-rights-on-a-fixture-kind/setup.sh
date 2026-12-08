#!/usr/bin/env bash
# A kubebuilder marker of the setup files gives the operator write rights on a fixture kind.
set -euo pipefail
bash "$(dirname "$0")/../healthy-tree.sh" "$1"
cd "$1/operator"
sed -i '1a // +kubebuilder:rbac:groups="",resources=configmaps;pods,verbs=create;update' internal/controller/fitness_setup.go
