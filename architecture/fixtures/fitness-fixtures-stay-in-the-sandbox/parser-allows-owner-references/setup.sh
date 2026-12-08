#!/usr/bin/env bash
# The parser does not read metadata.ownerReferences.
set -euo pipefail
bash "$(dirname "$0")/../healthy-tree.sh" "$1"
cd "$1/operator"
sed -i '/OwnerReferences \[\]any/d' pkg/fitnessscript/setup.go
