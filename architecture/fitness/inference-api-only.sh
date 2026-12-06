#!/usr/bin/env bash
# Rule: inference-api-only
# ADL: NEVER [inference-api-only] code calls a model any way but the OpenAI-compatible API at the endpoint Kubemoot assigns: no dependency file or production import names a vendor or engine SDK (Ollama, Anthropic, Gemini or Vertex, Bedrock, Cohere, Mistral, Groq, Hugging Face, the OpenAI vendor SDKs, langchaingo), no production code names a hosted vendor URL or an engine-native generate, chat or embedding path (/api/generate, /api/chat, /api/embed) outside the engine adapters (operator/internal/engine, accelerator-mcp/internal/engine and the OllamaModelControl of placement-core), and only the agent runtime's ChatModelPool builds an OpenAI chat model; KNOWN VIOLATION: agent-runtime still depends on quarkus-langchain4j-ollama for the injected static-fallback chat model, the one named exception, matched by its exact line and required to appear exactly once, until that model is built on the OpenAI-compatible client and the exception is removed from this rule
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: grep over the dependency files and the production sources (no depguard: one script covers Go, Java, Kotlin, Python, TypeScript and JavaScript).
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init inference-api-only "${1:-}"
q="[\"']"
# Vendor and engine SDKs in a dependency file. langchain4j-open-ai and the Spring AI OpenAI starter speak the
# OpenAI-compatible API to any server, so they are allowed. The plain openai package (npm and PyPI) is the vendor SDK.
sdk="ollama|anthropic|@anthropic-ai|gemini|genai|generativeai|vertexai|aiplatform|bedrock|boto3|cohere|mistral|groq|huggingface|langchaingo|com\\.openai|openai-java|openai-go|sashabaranov|langchain4j-(azure|jlama|watsonx|workers)|(^|${q}|[[:space:]])openai(\\[|${q}|[[:space:]=<>~!;]|\$)"
# The one named exception: the Quarkus Ollama extension of the agent runtime, behind the injected static-fallback chat model.
# Its exact line must appear exactly once, so a second copy of it, or a copy in another file, fails.
known='^\./agent-runtime/build\.gradle\.kts:[0-9]+:[[:space:]]*implementation\("io\.quarkiverse\.langchain4j:quarkus-langchain4j-ollama"\)'
while IFS= read -r hit; do
  [ -n "${hit}" ] && arch_fail "a dependency file names a vendor or engine SDK: ${hit}"
done < <(arch_dep_hits "${sdk}" "${known}")
uses="$(arch_dep_hits 'quarkus-langchain4j-ollama' | grep -cE "${known}" || true)"
[ "${uses}" = 1 ] || arch_fail "the named exception (quarkus-langchain4j-ollama in agent-runtime/build.gradle.kts) appears ${uses} times, and the rule allows it exactly once; when the static-fallback chat model is rebuilt on the OpenAI-compatible client, remove the exception from the rule"
# The same SDKs wherever a non-comment source line names them: module paths and Java packages (a fully-qualified use included), and the
# modules of Python and TypeScript, as a static or side-effect import, a from line, a require( or a dynamic import(. A package of ours or a message never counts.
src='github\.com/(ollama|sashabaranov|openai|anthropics|tmc/langchaingo|cohere-ai|mistralai)|google\.golang\.org/genai|cloud\.google\.com/go/(vertexai|aiplatform)|aws-sdk-go-v2/service/bedrock|com\.(openai|anthropic|cohere)\.|dev\.langchain4j\.model\.(ollama|anthropic|googleai|vertexai|azure|bedrock|mistralai|huggingface|cohere|jlama|watsonx)|io\.quarkiverse\.langchain4j\.(ollama|anthropic|vertexai|bedrock|watsonx)|com\.google\.(genai|cloud\.vertexai)|software\.amazon\.awssdk\.services\.bedrock|org\.springframework\.ai\.(ollama|anthropic|vertexai|bedrock|mistralai|huggingface|azure)'
mods='openai|ollama|anthropic|cohere|boto3|google\.generativeai|google\.genai|@anthropic-ai/[a-z-]+'
py="^[[:space:]]*(import|from)[[:space:]]+${q}?(${mods})(${q}|/|[[:space:]]|\$)|(require|import)\\([[:space:]]*${q}(${mods})(${q}|/)"
imports="$(arch_scan "${src}|${py}" '' drop '*.go' '*.java' '*.kt' '*.py' '*.ts' '*.svelte' '*.js')"
while IFS= read -r line; do
  [ -n "${line}" ] && arch_fail "uses a vendor or engine SDK: ${line}"
done <<<"${imports}"
vendor="$(arch_scan 'api\.openai\.com|api\.anthropic\.com|generativelanguage\.googleapis\.com|api\.groq\.com|api\.mistral\.ai|api\.cohere\.(ai|com)' '' drop '*.go' '*.java' '*.kt' '*.py' '*.ts' '*.svelte' '*.js' '*.properties' '*.yaml')"
while IFS= read -r line; do
  [ -n "${line}" ] && arch_fail "names a hosted vendor URL: ${line}"
done <<<"${vendor}"
# An engine-native path is a call. A route the sidecar registers to refuse it (HandleFunc) is not.
adapters='^\./(operator/internal/engine/|accelerator-mcp/internal/engine/|placement-core/src/main/java/ai/kubemoot/agent/modelserver/OllamaModelControl\.java)|HandleFunc'
native="$(arch_scan '/api/(generate|chat|embed|embeddings)([^a-z]|$)' "${adapters}" drop '*.go' '*.java' '*.kt' '*.py' '*.ts' '*.svelte' '*.js')"
while IFS= read -r line; do
  [ -n "${line}" ] && arch_fail "calls an engine-native path outside the engine adapters: ${line}"
done <<<"${native}"
# One place builds an OpenAI chat model, so every call goes to the endpoint the placement chose.
pool=agent-runtime/src/main/java/ai/kubemoot/agent/modelserver/ChatModelPool.java
builders="$(arch_scan 'OpenAi(Streaming)?ChatModel\.builder\(' "^\./${pool//./\\.}:" drop '*.java' '*.kt')"
while IFS= read -r line; do
  [ -n "${line}" ] && arch_fail "builds an OpenAI chat model outside ChatModelPool: ${line}"
done <<<"${builders}"
if [ ! -f "${pool}" ]; then
  arch_fail "${pool} is missing, so nothing can be checked"
elif ! grep -q 'OpenAiChatModel\.builder(' "${pool}"; then
  arch_fail "${pool} no longer builds the OpenAI-compatible chat model"
fi
arch_done
