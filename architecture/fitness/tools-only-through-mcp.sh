#!/usr/bin/env bash
# Rule: tools-only-through-mcp
# ADL: NEVER [tools-only-through-mcp] an agent reaches a tool any way but MCP through the gateway
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: arch_read_production_code (its lines, comments dropped, tests excluded), judged with grep.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init tools-only-through-mcp "${1:-}"

controller=operator/internal/controller/agent_controller.go
toolclient=agent-runtime/src/main/java/ai/kubemoot/agent/mcp/McpClientService.java
retrieval=agent-runtime/src/main/java/ai/kubemoot/agent/rag/RagClient.java
agent_java='^\./(agent-runtime|placement-core)/.*\.java:'

report() { # <case> <hits>: one finding per line
  local c="$1" line
  while IFS= read -r line; do
    [ -n "${line}" ] && arch_fail "${c}" "${line}"
  done <<<"$2"
}

# agent_hits <pattern>: the lines of production Java of the agent code that match.
agent_hits() { grep -E "${agent_java}" <<<"$(arch_read_production_code "$1")" || true; }

# tools-only-through-mcp/nothing-read: no agent controller, or no tool client, fails here and the cases that need them are not judged.
have_controller=1 have_client=1
[ -f "${controller}" ] || { have_controller=0; arch_fail nothing-read "${controller} is missing, so nothing was checked"; }
[ -f "${toolclient}" ] || { have_client=0; arch_fail nothing-read "${toolclient} is missing, so nothing was checked"; }

# tools-only-through-mcp/gateway-not-enabled
if [ "${have_controller}" -eq 1 ]; then
  if ! grep -E 'KUBEMOOT_GATEWAY_ENABLED' "${controller}" | grep -vE '^[[:space:]]*//' | grep -qE 'valueTrue|"true"'; then
    arch_fail gateway-not-enabled "${controller} does not set KUBEMOOT_GATEWAY_ENABLED to true on the agents it builds"
  fi
fi

if [ "${have_client}" -eq 1 ]; then
  # tools-only-through-mcp/mcp-library-elsewhere. The tool client and the retrieval client are allowed
  # (tools-only-through-mcp/mcp-clients); a comment line is not a use (tools-only-through-mcp/comments-not-read).
  report mcp-library-elsewhere "$(agent_hits 'io\.modelcontextprotocol' | grep -vE "^\./(${toolclient}|${retrieval}):" || true)"
  # tools-only-through-mcp/in-process-tool: the Tool annotation of langchain4j, or its import.
  report in-process-tool "$(agent_hits '@Tool([^A-Za-z0-9_]|$)|dev\.langchain4j\.agent\.tool\.(Tool([^A-Za-z0-9_]|$)|\*)')"
  # tools-only-through-mcp/starts-a-process
  report starts-a-process "$(agent_hits 'ProcessBuilder|Runtime\.getRuntime')"
fi
arch_done
