#!/usr/bin/env bash
# The fixture writer applies owner references.
set -euo pipefail
bash "$(dirname "$0")/../healthy-tree.sh" "$1"
cd "$1/operator"
sed -i '/GetOwnerReferences()/d' internal/controller/fitness_setup_apply.go
