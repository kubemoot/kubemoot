#!/usr/bin/env bash
# The variable is set without the Crew asking.
set -euo pipefail
bash "$(dirname "$0")/../healthy-tree.sh" "$1"
root="$1"
sed -i 's|crew == nil \|\| crew.Spec.Claims == nil \|\| !crew.Spec.Claims.Sourced|false|' "${root}/operator/internal/controller/agent_controller.go"
