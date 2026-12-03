#!/usr/bin/env bash
# Rule: retrieval-mode-declared
# ADL: NEVER [retrieval-mode-declared] retrieval reaches an agent by any path but spec.ragSources or an enabled <source>_search tool: only the agent environment builder writes the runtime's rag-sources, and only RagClient reads them
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: grep over the operator's controller package and the agent runtime's production code.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init retrieval-mode-declared "${1:-}"
# Engine: grep. A source reaches an agent in exactly one way: the operator's agent environment builder turns
# spec.ragSources into the runtime's rag-sources, and RagClient is the only reader of them. A tool reaches an agent
# through enabledTools, which the existing tool filtering already governs.
env_file=operator/internal/controller/agent_env_rag.go
rag_client=agent-runtime/src/main/java/ai/kubemoot/agent/rag/RagClient.java
if [ ! -f "${env_file}" ]; then
  arch_fail "${env_file} is missing, so nothing can be checked"
elif ! grep -q 'Spec\.RAGSources' "${env_file}"; then
  arch_fail "${env_file} does not build the agent's rag-sources from spec.ragSources"
fi
[ -f "${rag_client}" ] || arch_fail "${rag_client} is missing, so nothing can be checked"
writers="$(arch_scan 'KUBEMOOT_RAG_SOURCES_' '^\./operator/internal/controller/agent_env_rag\.go:' drop '*.go' '*.java' '*.ts' '*.sh' '*.yaml')"
while IFS= read -r line; do
  [ -n "${line}" ] && arch_fail "writes the runtime's rag-sources outside the agent environment builder: ${line}"
done <<<"${writers}"
readers="$(arch_scan 'ragSources\(\)' '^\./agent-runtime/src/main/java/ai/kubemoot/agent/(rag/RagClient|config/AgentProperties)\.java:' drop '*.java')"
while IFS= read -r line; do
  [ -n "${line}" ] && arch_fail "reads the configured RAG sources outside RagClient: ${line}"
done <<<"${readers}"
arch_done
