#!/usr/bin/env bash
# Rule: inference-api-only
# ADL: NEVER [inference-api-only] code calls a model any way but the OpenAI-compatible API at the endpoint Kubemoot assigns
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: arch_read_dependency_files, arch_read_production_code and arch_read_production_config, judged by grep over their evidence lines.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init inference-api-only "${1:-}"

HITS=""

# report <case> <what> <evidence>: one failure per evidence line, counted in the main shell.
report() {
  local case_id="$1" what="$2" evidence="$3" line
  while IFS= read -r line; do
    [ -n "${line}" ] && arch_fail "${case_id}" "${what}: ${line}"
  done <<<"${evidence}"
}

# scan <case> <reader> <pattern>: the matching lines go to HITS; a source that held nothing fails the case.
scan() {
  local case_id="$1" reader="$2" pattern="$3"
  HITS=""
  if ! HITS="$("${reader}" "${pattern}")"; then
    arch_fail "${case_id}" "the source ${reader#arch_read_} held nothing to read, so the case cannot be judged"
    return 1
  fi
  return 0
}

# Go modules and npm packages of the vendor and engine SDKs. The langchain4j, Quarkus and Spring AI OpenAI clients are not listed
# (inference-api-only/compatible-client), and nothing under github.com/kubemoot or ai.kubemoot is (inference-api-only/our-names).
go_npm='github\.com/(ollama/|anthropics/|google/generative-ai-go|openai/|sashabaranov/go-openai|tmc/langchaingo|cohere-ai/|mistralai/|huggingface/|aws/aws-sdk-go(-v2)?/service/bedrock)'
go_npm+='|google\.golang\.org/genai|cloud\.google\.com/go/(vertexai|aiplatform)|@(anthropic-ai|mistralai|huggingface)/|@google/(generative-ai|genai)'
go_npm+='|@google-cloud/vertexai|@aws-sdk/client-bedrock'
# Java and Kotlin packages of the same SDKs.
java_pkgs='dev\.langchain4j\.model\.(ollama|anthropic|googleai|vertexai|bedrock|cohere|mistralai|huggingface)'
java_pkgs+='|io\.quarkiverse\.langchain4j\.(ollama|anthropic|vertexai|bedrock|cohere|mistralai|huggingface)'
java_pkgs+='|org\.springframework\.ai\.(ollama|anthropic|vertexai|bedrock|cohere|mistralai|huggingface)'
java_pkgs+='|com\.(openai|anthropic|cohere|theokanning\.openai)\.|com\.google\.(genai|cloud\.vertexai|ai\.client\.generativeai)'
java_pkgs+='|software\.amazon\.awssdk\.services\.bedrock|io\.github\.(ollama4j|amithkoujalgi)'
# Package, module or artifact names as a dependency file writes them.
dep_names='openai|openai-java|openai-go|go-openai|anthropic|ollama|ollama4j|cohere|cohere-ai|mistralai|groq|groq-sdk|boto3|huggingface[_-]hub'
dep_names+='|google-generativeai|google-genai|google-cloud-aiplatform|langchaingo|com\.openai|com\.anthropic'
dep_names+='|(quarkus-)?langchain4j-(ollama|anthropic|google-ai-gemini|vertex-ai[a-z-]*|bedrock|cohere|mistral-ai|hugging-face)'
dep_names+='|spring-ai-[a-z-]*(ollama|anthropic|vertex|bedrock|mistral|huggingface|cohere)[a-z-]*'
dep_re="(^|[^A-Za-z0-9_.@-]|node_modules/)(${dep_names})([^A-Za-z0-9_-]|\$)|(^|[^A-Za-z0-9_.])(${go_npm})"
# The bare module names, only as the module of an import of any form.
mods='openai|anthropic|ollama|cohere|boto3|google\.generativeai|google\.genai|@anthropic-ai'
py_import="^[[:space:]]*(import|from)[[:space:]]+(${mods})([[:space:]]|\\.|,|;|/|\$)|^[[:space:]]*from[[:space:]]+google[[:space:]]+import[[:space:]]+.*(genai|generativeai)"
js_import="(^|[^A-Za-z0-9_.])(from[[:space:]]+|import[[:space:]]*|import[[:space:]]*\\([[:space:]]*|require[[:space:]]*\\([[:space:]]*)[\"'](${mods})([\"'/])"
code_re="(^|[^A-Za-z0-9_.])(${go_npm}|${java_pkgs})|${py_import}|${js_import}"
url_re='api\.openai\.com|api\.anthropic\.com|generativelanguage\.googleapis\.com|api\.groq\.com|api\.mistral\.ai|api\.cohere\.ai|api\.cohere\.com'
# A whole engine-native path: a trailing slash or a query string after it does not change it, more name or a segment of its own does.
native_re='/api/(generate|chat|embed|embeddings)/?([^A-Za-z0-9_/.-]|$)'
adapters_re='^\./(operator/internal/engine/|accelerator-mcp/internal/engine/|placement-core/src/main/java/ai/kubemoot/agent/modelserver/OllamaModelControl\.java:)'
route_re=':[0-9]+:.*Handle(Func)?[[:space:]]*\('
builder_re='OpenAi(Streaming)?ChatModel[[:space:]]*\.[[:space:]]*builder[[:space:]]*\('
pool_re='^\./agent-runtime/src/main/java/ai/kubemoot/agent/modelserver/ChatModelPool\.java:'
pool_build_re='OpenAiChatModel[[:space:]]*\.[[:space:]]*builder[[:space:]]*\('

# [inference-api-only/nothing-read] a tree with no dependency file fails with this case, and the dependency case is not judged.
# [inference-api-only/sdk-dependency] a dependency file names a vendor or engine SDK by its package, module or artifact name.
# The OpenAI-compatible client libraries are allowed (inference-api-only/compatible-client): they are not in the lists above.
if ! HITS="$(arch_read_dependency_files "${dep_re}")"; then
  arch_fail nothing-read "the tree holds no dependency file, so nothing was checked"
else
  report sdk-dependency "a dependency file names a vendor or engine SDK" "${HITS}"
fi

# [inference-api-only/sdk-in-code] production code names a vendor or engine SDK: a package or module path anywhere in a line,
# a bare module name only as the module of an import. Names of Kubemoot's own and the OpenAI-compatible clients are not SDKs
# (inference-api-only/our-names, inference-api-only/compatible-client): the lists hold neither, and a bare word outside an import
# does not match.
if scan sdk-in-code arch_read_production_code "${code_re}"; then
  report sdk-in-code "production code names a vendor or engine SDK" "${HITS}"
fi

# [inference-api-only/vendor-url] production code or production configuration names the API host of a hosted vendor.
code_hits="" config_hits="" code_rc=0 config_rc=0
code_hits="$(arch_read_production_code "${url_re}")" || code_rc=1
config_hits="$(arch_read_production_config "${url_re}")" || config_rc=1
if [ "${code_rc}" -eq 1 ] && [ "${config_rc}" -eq 1 ]; then
  arch_fail vendor-url "the tree holds no production code and no production configuration, so the case cannot be judged"
else
  report vendor-url "names the API host of a hosted vendor" "${code_hits}"
  report vendor-url "names the API host of a hosted vendor" "${config_hits}"
fi

# [inference-api-only/native-path] production code outside the engine adapters names an engine-native path as a whole path.
# [inference-api-only/longer-path] a longer path that only begins with a native one is not matched by native_re.
# [inference-api-only/refusing-route] a line that registers the path with Handle or HandleFunc serves it, and is not a call.
if scan native-path arch_read_production_code "${native_re}"; then
  native_hits="$(grep -vE "${adapters_re}" <<<"${HITS}" | grep -vE "${route_re}" || true)"
  report native-path "names an engine-native path outside the engine adapters" "${native_hits}"
fi

# [inference-api-only/one-builder] the chat model pool calls the builder of OpenAiChatModel, and no other production code calls
# the builder of OpenAiChatModel or OpenAiStreamingChatModel; naming the class is not building one (builder_re needs the call).
if scan one-builder arch_read_production_code "${builder_re}"; then
  grep -E "${pool_re}" <<<"${HITS}" | grep -qE "${pool_build_re}" ||
    arch_fail one-builder "the chat model pool is missing or does not call the builder of OpenAiChatModel"
  builder_hits="$(grep -vE "${pool_re}" <<<"${HITS}" || true)"
  report one-builder "builds an OpenAI chat model outside the chat model pool" "${builder_hits}"
fi

arch_done
