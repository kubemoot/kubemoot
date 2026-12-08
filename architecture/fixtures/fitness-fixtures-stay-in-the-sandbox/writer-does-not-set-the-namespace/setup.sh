#!/usr/bin/env bash
# The fixture writer keeps the namespace a manifest names.
set -euo pipefail
bash "$(dirname "$0")/../healthy-tree.sh" "$1"
cd "$1/operator"
sed -i '/obj.SetNamespace(sandbox)/d' internal/controller/fitness_setup_apply.go
