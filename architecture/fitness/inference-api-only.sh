#!/usr/bin/env bash
# Rule: inference-api-only
# ADL: NEVER [inference-api-only] code calls a model any way but the OpenAI-compatible API at the endpoint Kubemoot assigns: no dependency file or production import names a vendor or engine SDK (Ollama, Anthropic, Gemini or Vertex, Bedrock, Cohere, Mistral, Groq, Hugging Face, the OpenAI vendor SDKs, langchaingo), no production code names a hosted vendor URL or an engine-native generate, chat or embedding path (/api/generate, /api/chat, /api/embed) outside the engine adapters (operator/internal/engine, accelerator-mcp/internal/engine and the OllamaModelControl of placement-core), and only the agent runtime's ChatModelPool builds an OpenAI chat model; KNOWN VIOLATION: agent-runtime still depends on quarkus-langchain4j-ollama for the injected static-fallback chat model, the one named exception until that model is built on the OpenAI-compatible client
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: grep over the dependency files and the production sources (no depguard: one script covers Go, Java, Python and TypeScript).
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init inference-api-only "${1:-}"
# Vendor and engine SDKs in a dependency file. langchain4j-open-ai and the Spring AI OpenAI starter speak the
# OpenAI-compatible API to any server, so they are allowed.
sdk='ollama|anthropic|gemini|genai|generativeai|vertexai|aiplatform|bedrock|cohere|mistral|groq|huggingface|langchaingo|com\.openai|openai-java|openai-go|sashabaranov|langchain4j-(azure|jlama|watsonx|workers)'
# The one named exception: the Quarkus Ollama extension of the agent runtime, behind the injected static-fallback chat model.
known='^\./agent-runtime/build\.gradle\.kts:[0-9]+:[[:space:]]*implementation\("io\.quarkiverse\.langchain4j:quarkus-langchain4j-ollama"\)'
while IFS= read -r hit; do
  [ -n "${hit}" ] && arch_fail "a dependency file names a vendor or engine SDK: ${hit}"
done < <(arch_dep_hits "${sdk}" "${known}")
# The same SDKs as an import names them: module paths, Java packages and Python or TypeScript modules. A package of ours or a message never counts.
src='github\.com/(ollama|sashabaranov|openai|anthropics|tmc/langchaingo|cohere-ai|mistralai)|google\.golang\.org/genai|cloud\.google\.com/go/(vertexai|aiplatform)|aws-sdk-go-v2/service/bedrock|com\.(openai|anthropic|cohere)\.|dev\.langchain4j\.model\.(ollama|anthropic|googleai|vertexai|azure|bedrock|mistralai|huggingface|cohere|jlama|watsonx)|io\.quarkiverse\.langchain4j\.(ollama|anthropic|vertexai|bedrock|watsonx)|com\.google\.(genai|cloud\.vertexai)|software\.amazon\.awssdk\.services\.bedrock|org\.springframework\.ai\.(ollama|anthropic|vertexai|bedrock|mistralai|huggingface|azure)'
py='^[[:space:]]*(import|from)[[:space:]]+(openai|ollama|anthropic|cohere|boto3|google\.generativeai|google\.genai)\b|from[[:space:]]+.(openai|ollama|@anthropic-ai/[a-z-]+).'
imports="$(arch_scan "^[[:space:]]*(import|from)[[:space:]].*(${src})|^[[:space:]]*([a-z_]+[[:space:]]+)?\"(${src})[^\"]*\"[[:space:]]*\$|${py}" '' drop '*.go' '*.java' '*.py' '*.ts' '*.svelte')"
while IFS= read -r line; do
  [ -n "${line}" ] && arch_fail "imports a vendor or engine SDK: ${line}"
done <<<"${imports}"
vendor="$(arch_scan 'api\.openai\.com|api\.anthropic\.com|generativelanguage\.googleapis\.com|api\.groq\.com|api\.mistral\.ai|api\.cohere\.(ai|com)' '' drop '*.go' '*.java' '*.py' '*.ts' '*.svelte' '*.properties' '*.yaml')"
while IFS= read -r line; do
  [ -n "${line}" ] && arch_fail "names a hosted vendor URL: ${line}"
done <<<"${vendor}"
# An engine-native path is a call. A route the sidecar registers to refuse it (HandleFunc) is not.
adapters='^\./(operator/internal/engine/|accelerator-mcp/internal/engine/|placement-core/src/main/java/ai/kubemoot/agent/modelserver/OllamaModelControl\.java)|HandleFunc'
native="$(arch_scan '/api/(generate|chat|embed|embeddings)([^a-z]|$)' "${adapters}" drop '*.go' '*.java' '*.py' '*.ts' '*.svelte')"
while IFS= read -r line; do
  [ -n "${line}" ] && arch_fail "calls an engine-native path outside the engine adapters: ${line}"
done <<<"${native}"
# One place builds an OpenAI chat model, so every call goes to the endpoint the placement chose.
pool=agent-runtime/src/main/java/ai/kubemoot/agent/modelserver/ChatModelPool.java
builders="$(arch_scan 'OpenAi(Streaming)?ChatModel\.builder\(' "^\./${pool//./\\.}:" drop '*.java')"
while IFS= read -r line; do
  [ -n "${line}" ] && arch_fail "builds an OpenAI chat model outside ChatModelPool: ${line}"
done <<<"${builders}"
if [ ! -f "${pool}" ]; then
  arch_fail "${pool} is missing, so nothing can be checked"
elif ! grep -q 'OpenAiChatModel\.builder(' "${pool}"; then
  arch_fail "${pool} no longer builds the OpenAI-compatible chat model"
fi
arch_done
