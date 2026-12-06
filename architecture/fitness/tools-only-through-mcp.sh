#!/usr/bin/env bash
# Rule: tools-only-through-mcp
# ADL: NEVER [tools-only-through-mcp] an agent reaches a tool any way but MCP through the gateway: the operator sets KUBEMOOT_GATEWAY_ENABLED to true on every agent it builds, the MCP client library is imported only by McpClientService (tools) and RagClient (the retrieval contract), and the agent runtime and placement-core hold no in-process tool (no langchain4j Tool annotation) and start no process (no ProcessBuilder or Runtime exec)
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: grep over the agent runtime and placement-core sources (an ArchUnit test would need a second build; the imports are one line each).
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init tools-only-through-mcp "${1:-}"
agent="operator/internal/controller/agent_controller.go"
mcp="agent-runtime/src/main/java/ai/kubemoot/agent/mcp/McpClientService.java"
if [ ! -f "${agent}" ]; then
  arch_fail "${agent} is missing, so nothing can be checked"
elif ! grep -qE '"KUBEMOOT_GATEWAY_ENABLED", Value: valueTrue' "${agent}"; then
  arch_fail "${agent} does not set KUBEMOOT_GATEWAY_ENABLED to true on the agent it builds: the agent would not reach its tools through the gateway"
fi
[ -f "${mcp}" ] || arch_fail "${mcp} is missing, so nothing can be checked"
# Only the tool client and the retrieval client open an MCP connection.
mcpok='^\./agent-runtime/src/main/java/ai/kubemoot/agent/(mcp/McpClientService|rag/RagClient)\.java:'
for dir in agent-runtime placement-core; do
  hits="$(arch_scan 'io\.modelcontextprotocol' "${mcpok}" drop '*.java' | grep "^\./${dir}/" || true)"
  while IFS= read -r line; do
    [ -n "${line}" ] && arch_fail "uses the MCP library outside McpClientService and RagClient: ${line}"
  done <<<"${hits}"
  # No tool that lives in the agent, and no process the agent starts: a tool is somebody else's MCP server.
  hits="$(arch_scan 'langchain4j\.agent\.tool\.Tool;|@Tool\b|ProcessBuilder|Runtime\.getRuntime\(\)' '' drop '*.java' | grep "^\./${dir}/" || true)"
  while IFS= read -r line; do
    [ -n "${line}" ] && arch_fail "holds an in-process tool or starts a process: ${line}"
  done <<<"${hits}"
done
arch_done
