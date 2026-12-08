#!/usr/bin/env bash
# ensureReadBinding binds the suite's read role without checking the chart's list.
set -euo pipefail
bash "$(dirname "$0")/../healthy-tree.sh" "$1"
cd "$1/operator"
sed -i 's|!r.sandboxReadRoleAllowed(role)|role == ""|' internal/controller/fitness_setup.go
