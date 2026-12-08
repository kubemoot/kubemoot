#!/usr/bin/env bash
# The fixture writer applies any kind.
set -euo pipefail
bash "$(dirname "$0")/../healthy-tree.sh" "$1"
cd "$1/operator"
sed -i '/FixtureAPIVersion(/d' internal/controller/fitness_setup_apply.go
