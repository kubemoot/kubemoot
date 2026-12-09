#!/usr/bin/env bash
# The sidecar publishes claims whatever the Crew asked.
set -euo pipefail
bash "$(dirname "$0")/../healthy-tree.sh" "$1"
root="$1"
sed -i 's|a2a.WithoutClaims(evidence)|evidence|' "${root}/agent-sidecar/internal/bus/turnrun.go"
