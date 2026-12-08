#!/usr/bin/env bash
# The wait file creates an object.
set -euo pipefail
bash "$(dirname "$0")/../healthy-tree.sh" "$1"
cd "$1/operator"
sed -i 's|return c.Get(ctx, key, obj)|return c.Create(ctx, obj)|' internal/controller/fitness_setup_wait.go
