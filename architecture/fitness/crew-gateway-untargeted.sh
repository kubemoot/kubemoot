#!/usr/bin/env bash
# Rule: crew-gateway-untargeted
# ADL: NEVER [crew-gateway-untargeted] code targets a crew's own <crew>-discussion gateway by name
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init crew-gateway-untargeted "${1:-}"
# crewscope names the crew's RBAC objects crew-<ns>-<crew>-discussion and the bus contract names the
# service host; neither is code that calls the gateway.
hits="$(arch_scan '(%[sv]|\$\{[^}]*\}|\{crew\}|<crew>|\+ *["'"'"'`]?)-discussion|["'"'"'`]-discussion["'"'"'`]' \
  '^\./operator/pkg/(crewscope|bus/schema)/' drop '*.go' '*.java' '*.ts' '*.svelte' '*.sh' '*.yaml' '*.tpl')"
while IFS= read -r line; do
  [ -n "${line}" ] && arch_fail "targets a crew's own <crew>-discussion gateway: ${line}"
done <<<"${hits}"
arch_done
