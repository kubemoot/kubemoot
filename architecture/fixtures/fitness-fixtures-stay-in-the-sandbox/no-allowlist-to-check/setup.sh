#!/usr/bin/env bash
# The allowlist markers are gone, so nothing can be checked.
set -euo pipefail
bash "$(dirname "$0")/../healthy-tree.sh" "$1"
cd "$1/operator"
sed -i '/fixture-kinds/d' pkg/fitnessscript/setup.go
