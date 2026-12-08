#!/usr/bin/env bash
# The fixture writer sets the namespace from the manifest.
set -euo pipefail
bash "$(dirname "$0")/../healthy-tree.sh" "$1"
cd "$1/operator"
sed -i 's|obj.SetNamespace(sandbox)|obj.SetNamespace(obj.GetNamespace())|' internal/controller/fitness_setup_apply.go
