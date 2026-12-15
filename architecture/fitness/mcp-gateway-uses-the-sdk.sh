#!/usr/bin/env bash
# Rule: mcp-gateway-uses-the-sdk
# ADL: NEVER [mcp-gateway-uses-the-sdk] a production class of the MCP gateway builds or reads the protocol's messages, or carries them on a transport of its own, instead of reaching MCP through the SDK
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: arch_read_production_code, narrowed to the gateway's own directory and judged with grep -E for the quoted jsonrpc key, the SDK envelope types, quoted MCP method names and a class that implements or extends an MCP transport interface.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init mcp-gateway-uses-the-sdk "${1:-}"

gateway='mcp-gateway/src/main'
inside="^\./${gateway}/"
envelope='"jsonrpc"'
types='\bJSONRPC(Request|Response|Notification|Message)\b'
methods='"(initialize|tools/list|tools/call|resources/list|resources/read|prompts/list|prompts/get|notifications/[^"]*)"'
transport='\b(implements|extends)\b[^{]*\bMcp(Client|Server)?Transport\b'

# report <case> <what> <lines>: one failure per line of evidence.
report() {
  local case_id="$1" what="$2" line
  while IFS= read -r line; do
    [ -n "${line}" ] && arch_fail "${case_id}" "${what}: ${line}"
  done <<<"$3"
  return 0
}

# gateway_lines <pattern>: the evidence lines of the gateway's own production code that match the pattern.
gateway_lines() { grep -E "${inside}" <<<"${code}" | grep -iE "^[^:]+:[0-9]+:.*(${1})" || true; }

# nothing-read: no production code of the gateway. The tree was not checked, so no other case is judged.
code=""
have_code=1
code="$(arch_read_production_code)" || have_code=0
if [ "${have_code}" -eq 0 ] || [ -z "$(grep -E "${inside}" <<<"${code}" || true)" ]; then
  arch_fail nothing-read "the tree holds no production code of the gateway (${gateway}), so nothing was checked"
  arch_done
  exit 0
fi

# sdk-types (allowed), comments-not-read (allowed), tests-not-read (allowed), other-components-not-read (allowed):
# the SDK's own types, builders and shipped transports never match the patterns below; the reader drops comment lines
# and test files; only the gateway directory is judged.

# jsonrpc-envelope
report jsonrpc-envelope "the gateway names the quoted key jsonrpc" "$(gateway_lines "${envelope}")"
report jsonrpc-envelope "the gateway uses an SDK envelope type directly" "$(gateway_lines "${types}")"

# method-in-body
report method-in-body "the gateway names an MCP method as a quoted string" "$(gateway_lines "${methods}")"

# own-transport
report own-transport "the gateway implements an MCP transport of its own" "$(gateway_lines "${transport}")"
arch_done
