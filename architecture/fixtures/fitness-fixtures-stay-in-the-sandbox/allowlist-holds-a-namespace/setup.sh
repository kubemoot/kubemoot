#!/usr/bin/env bash
# A Namespace is a fixture kind: a fixture could make a namespace of its own.
set -euo pipefail
bash "$(dirname "$0")/../healthy-tree.sh" "$1"
cd "$1/operator"
sed -i 's|"ConfigMap":  "v1",|"ConfigMap":  "v1",\n\t"Namespace":  "v1",|' pkg/fitnessscript/setup.go
