#!/usr/bin/env bash
# Rule: tool-index-reads-the-server
# ADL: NEVER [tool-index-reads-the-server] the tool index of an MCPServer is a registry source: the operator generates it as an mcp-server source, which the indexer reads with the protocol's tools/list, because a tool server is not a registry and has no catalog API to call
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: awk and grep over the MCPServer controller.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init tool-index-reads-the-server "${1:-}"
# Engine: the function that builds an MCPServer's tool index RAGSource must name the mcp-server source type and no
# registry type or registry source; a tree without it fails.
ctl=operator/internal/controller/mcpserver_controller.go
if [ ! -f "${ctl}" ]; then
  arch_fail "${ctl} is missing, so the tool index of an MCPServer cannot be checked"
else
  body="$(awk 'index($0, "func buildMCPServerToolIndexRAGSource(") == 1 {f=1} f {print} f && /^}/ {exit}' "${ctl}")"
  if [ -z "${body}" ]; then
    arch_fail "${ctl} has no buildMCPServerToolIndexRAGSource"
  else
    grep -q 'RAGSourceTypeMCPServer' <<<"${body}" || arch_fail "the tool index of an MCPServer is not an mcp-server source"
    if grep -qE 'RAGSourceTypeMCPRegistry|MCPRegistry:' <<<"${body}"; then
      arch_fail "the tool index of an MCPServer names a registry source: a tool server is not a registry"
    fi
  fi
fi
arch_done
