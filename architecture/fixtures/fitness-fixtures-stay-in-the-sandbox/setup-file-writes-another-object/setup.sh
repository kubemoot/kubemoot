#!/usr/bin/env bash
# The setup file writes an object that is not the sandbox, its quota or the status.
set -euo pipefail
bash "$(dirname "$0")/../healthy-tree.sh" "$1"
cd "$1/operator"
sed -i 's|return r.Create(ctx, ns)|return r.Create(ctx, clusterRole)|' internal/controller/fitness_setup.go
