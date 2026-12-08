#!/usr/bin/env bash
# A Secret is a fixture kind: a fixture could carry credentials.
set -euo pipefail
bash "$(dirname "$0")/../healthy-tree.sh" "$1"
cd "$1/operator"
sed -i 's|"ConfigMap":  "v1",|"ConfigMap":  "v1",\n\t"Secret":     "v1",|' pkg/fitnessscript/setup.go
