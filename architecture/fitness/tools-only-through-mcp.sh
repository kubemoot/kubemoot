#!/usr/bin/env bash
# Rule: tools-only-through-mcp
# ADL: NEVER [tools-only-through-mcp] an agent reaches a tool any way but MCP through the gateway
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: arch_read_production_code over the Java of the agent code, and grep over the agent controller and the two MCP clients, judged by bash extended regular expressions.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init tools-only-through-mcp "${1:-}"

controller=operator/internal/controller/agent_controller.go
tool_client=agent-runtime/src/main/java/ai/kubemoot/agent/mcp/McpClientService.java
retrieval_client=agent-runtime/src/main/java/ai/kubemoot/agent/rag/RagClient.java
scope='^\./(agent-runtime|placement-core)/.*\.java:'

# code_lines: the evidence lines of the agent code's production Java that match a loose pattern, comment lines already dropped.
code_lines() {
  local hits
  hits="$(arch_read_production_code "$1")" || return 0
  grep -E "${scope}" <<<"${hits}" || true
}

# judge <case> <what> <want> <skip-path> <hits>: each evidence line whose text matches want (case-sensitive) fails the case, unless its path is skip-path.
judge() {
  local id="$1" what="$2" want="$3" skip="$4" hits="$5" line path text
  while IFS= read -r line; do
    [ -n "${line}" ] || continue
    path="${line%%:*}"
    text="${line#*:}"
    text="${text#*:}"
    if [ -n "${skip}" ] && [[ ${path#./} =~ ${skip} ]]; then continue; fi
    if [[ ${text} =~ ${want} ]]; then arch_fail "${id}" "${what}: ${line}"; fi
  done <<<"${hits}"
}

# code_names <file> <name>: the non-comment lines of one file that name it.
code_names() {
  grep -nF -- "$2" "$1" | grep -vE '^[0-9]+:[[:space:]]*(//|\*|/\*)' || true
}

# nothing-read: no agent controller, or no tool client, means nothing was checked.
have_controller=0 have_tool_client=0
[ -f "${controller}" ] && have_controller=1
[ -f "${tool_client}" ] && have_tool_client=1
[ "${have_controller}" = 1 ] || arch_fail nothing-read "${controller} is missing, so nothing was checked"
[ "${have_tool_client}" = 1 ] || arch_fail nothing-read "${tool_client} is missing, so nothing was checked"

# gateway-not-enabled: the agent controller sets KUBEMOOT_GATEWAY_ENABLED to true on the agents it builds.
if [ "${have_controller}" = 1 ]; then
  setting="$(code_names "${controller}" KUBEMOOT_GATEWAY_ENABLED)"
  if ! [[ ${setting} =~ Value:[[:space:]]*(valueTrue|\"true\") ]]; then
    arch_fail gateway-not-enabled "${controller} does not set KUBEMOOT_GATEWAY_ENABLED to true: ${setting:-no line names it}"
  fi
fi

# mcp-library-elsewhere: the MCP client library is named only in the tool client and the retrieval client.
judge mcp-library-elsewhere "the MCP client library is named outside the tool client and the retrieval client" 'io\.modelcontextprotocol' \
  "^(${tool_client}|${retrieval_client})$" "$(code_lines 'io\.modelcontextprotocol')"

# in-process-tool: the Tool annotation of langchain4j, or its import, is never in the agent code.
judge in-process-tool "a tool of the agent's own" '@(dev\.langchain4j\.agent\.tool\.)?Tool\b|import[[:space:]]+(static[[:space:]]+)?dev\.langchain4j\.agent\.tool\.Tool[[:space:]]*;' "" \
  "$(code_lines '@Tool|agent\.tool\.Tool')"

# starts-a-process: ProcessBuilder or Runtime.getRuntime is never in the agent code.
judge starts-a-process "the agent code starts a process" 'ProcessBuilder|Runtime\.getRuntime' "" \
  "$(code_lines 'ProcessBuilder|Runtime\.getRuntime')"

# mcp-clients: each client that is here names the MCP client library; comment lines are not read (comments-not-read).
for client in "${tool_client}" "${retrieval_client}"; do
  [ -f "${client}" ] || continue
  [ -n "$(code_names "${client}" io.modelcontextprotocol)" ] || arch_fail mcp-clients "${client} does not name the MCP client library"
done
arch_done
