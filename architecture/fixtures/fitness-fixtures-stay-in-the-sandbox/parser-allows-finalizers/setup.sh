#!/usr/bin/env bash
# The parser does not read metadata.finalizers: a fixture could hold the sandbox in Terminating.
set -euo pipefail
bash "$(dirname "$0")/../healthy-tree.sh" "$1"
cd "$1/operator"
sed -i '/Finalizers      \[\]string/d' pkg/fitnessscript/setup.go
