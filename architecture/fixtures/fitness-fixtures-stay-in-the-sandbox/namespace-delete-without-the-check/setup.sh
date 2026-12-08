#!/usr/bin/env bash
# A namespace is deleted with no check that it is this trial's sandbox.
set -euo pipefail
bash "$(dirname "$0")/../healthy-tree.sh" "$1"
cd "$1/operator"
sed -i 's|if isSandboxOf(ns, cf) {|if true {|' internal/controller/fitness_setup.go
