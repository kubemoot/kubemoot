#!/usr/bin/env bash
# Rule: inference-api-only
# ADL: NEVER [inference-api-only] code calls a model any way but the OpenAI-compatible API at the endpoint Kubemoot assigns
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: arch_read_dependency_files, arch_read_production_code and arch_read_production_config, judged line by line with bash extended regular expressions.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init inference-api-only "${1:-}"

bt=$'\x60'
q="[\"']"

# judge <case> <what> <ci> <want> <drop> <skip> <hits>: every evidence line (./path:line:text) whose text matches want fails the case,
# unless its text matches drop or its path matches skip. ci=1 matches without regard to letter case.
judge() {
  local id="$1" what="$2" ci="$3" want="$4" drop="$5" skip="$6" hits="$7" line path text
  if [ "${ci}" = 1 ]; then shopt -s nocasematch; else shopt -u nocasematch; fi
  while IFS= read -r line; do
    [ -n "${line}" ] || continue
    path="${line%%:*}"
    text="${line#*:}"
    text="${text#*:}"
    if [ -n "${skip}" ] && [[ ${path} =~ ${skip} ]]; then continue; fi
    if [ -n "${drop}" ] && [[ ${text} =~ ${drop} ]]; then continue; fi
    if [[ ${text} =~ ${want} ]]; then arch_fail "${id}" "${what}: ${line}"; fi
  done <<<"${hits}"
  shopt -u nocasematch
}

# strip_ours: a name of Kubemoot's own (a package under github.com/kubemoot or ai.kubemoot) is not an SDK, so it is cut from the evidence.
strip_ours() {
  sed -E 's#github\.com/kubemoot[^"[:space:]]*##g; s#ai\.kubemoot[A-Za-z0-9_.]*##g'
}

# The words that can start an SDK name; the readers narrow the evidence by them and the strict patterns below judge it.
loose='openai|anthropic|ollama|genai|generativeai|generative-ai|vertexai|vertex-ai|aiplatform|bedrock|cohere|mistral|groq|huggingface|hugging-face|boto3|langchaingo|langchain4j|springframework\.ai|spring-ai|googleai|gemini|watsonx'

# The Go modules of the vendor and engine SDKs.
gomods='github\.com/(ollama/|anthropics/|liushuangls/go-anthropic|sashabaranov/go-openai|openai/openai-go|tmc/langchaingo|cohere-ai/|google/generative-ai-go|gage-technologies/mistral-go|conneroisu/groq-go|hupe1980/go-huggingface)|google\.golang\.org/genai|cloud\.google\.com/go/(vertexai|aiplatform)|github\.com/aws/aws-sdk-go(-v2)?/service/bedrock'

# inference-api-only/sdk-dependency: a dependency file names one of the SDKs by its package, module or artifact name.
# The allowances our-names and compatible-client are honored here: langchain4j-open-ai, quarkus-langchain4j-openai, the Spring AI OpenAI
# starter and every name under github.com/kubemoot or ai.kubemoot are not in the patterns.
depspec="${gomods}|openai-java|anthropic-java|ollama4j|openai-go|go-openai|go-anthropic|anthropic-sdk-go|langchaingo|(quarkus-)?langchain4j-(ollama|anthropic|google-ai-gemini|vertex-ai|vertex-ai-gemini|bedrock|cohere|mistral-ai|hugging-?face|ai-gemini|watsonx)|spring-ai-(starter-model-)?(ollama|anthropic|vertex-ai-gemini|vertex-ai-embedding|bedrock|bedrock-converse|mistral-ai|huggingface|cohere)|com\.google\.genai|google-genai|google-generativeai|google-cloud-(vertexai|aiplatform)|software\.amazon\.awssdk[:/]bedrock|bedrockruntime|@anthropic-ai/|@google/(generative-ai|genai)|@google-cloud/(vertexai|aiplatform)|@aws-sdk/client-bedrock|@mistralai/|@huggingface/|cohere-ai|groq-sdk|huggingface[-_]hub"
depbare='(^|[^A-Za-z0-9_./@-]|node_modules/)(openai|ollama|anthropic|boto3|cohere|mistralai|groq|vertexai)([^A-Za-z0-9_./@-]|$)'
nodeps=0
if deps="$(arch_read_dependency_files "${loose}")"; then
  deps="$(strip_ours <<<"${deps}")"
  judge sdk-dependency "a dependency file names a vendor or engine SDK" 0 "${depspec}|${depbare}" "" "" "${deps}"
else
  nodeps=1
fi

# inference-api-only/sdk-in-code: production code names one of the SDKs, as a package or module path anywhere in a line, or as the bare
# module of an import of any form. The allowances our-names and compatible-client are honored: Kubemoot's own names are cut from the
# evidence, a bare SDK word outside an import (the string "openai", OpenAiChatModel) matches no import form, and the OpenAI-compatible
# client packages are not in the patterns.
pkgs="${gomods}|com\.openai\.|com\.anthropic\.|com\.google\.genai\.|com\.google\.cloud\.(vertexai|aiplatform)|software\.amazon\.awssdk\.services\.bedrock|io\.github\.ollama4j|dev\.langchain4j\.model\.(ollama|anthropic|googleai|vertexai|bedrock|cohere|mistralai|huggingface)|io\.quarkiverse\.langchain4j\.(ollama|anthropic|ai\.gemini|vertexai|bedrock|mistralai|huggingface|watsonx)|org\.springframework\.ai\.(ollama|anthropic|vertexai|bedrock|mistralai|huggingface|cohere)"
jsmod='(ollama|openai|anthropic|groq-sdk|cohere-ai|@anthropic-ai/[A-Za-z0-9._/-]+|@google/(genai|generative-ai)|@google-cloud/(vertexai|aiplatform)|@aws-sdk/client-bedrock[A-Za-z0-9-]*|@mistralai/[A-Za-z0-9._/-]+|@huggingface/[A-Za-z0-9._/-]+)'
jsimp="(^|[^A-Za-z0-9_])(from|import|require)[[:space:]]*\\(?[[:space:]]*${q}${jsmod}(/[^\"']*)?${q}"
pymod='(openai|anthropic|ollama|boto3|cohere|mistralai|groq|huggingface_hub|vertexai|google\.genai|google\.generativeai|google\.cloud\.aiplatform)'
pyimp="^[[:space:]]*import[[:space:]]+([A-Za-z0-9_.]+([[:space:]]+as[[:space:]]+[A-Za-z0-9_]+)?[[:space:]]*,[[:space:]]*)*${pymod}(\\.[A-Za-z0-9_.]+)?([[:space:]]|,|;|\$)"
pyfrom="^[[:space:]]*from[[:space:]]+${pymod}(\\.[A-Za-z0-9_.]+)?[[:space:]]+import|^[[:space:]]*from[[:space:]]+google(\\.cloud)?[[:space:]]+import[[:space:]].*(genai|generativeai|aiplatform)"
if hits="$(arch_read_production_code "${loose}")"; then
  hits="$(strip_ours <<<"${hits}")"
  judge sdk-in-code "production code names a vendor or engine SDK" 0 "${pkgs}|${jsimp}|${pyimp}|${pyfrom}" "" "" "${hits}"
else
  arch_fail sdk-in-code "the tree holds no production code, so nothing can be checked"
fi

# inference-api-only/vendor-url: production code or production configuration names the API host of a hosted vendor.
vendor='api\.openai\.com|api\.anthropic\.com|generativelanguage\.googleapis\.com|api\.groq\.com|api\.mistral\.ai|api\.cohere\.(ai|com)'
have=0
if hits="$(arch_read_production_code "${vendor}")"; then
  have=1
  judge vendor-url "production code names the API host of a hosted vendor" 1 "${vendor}" "" "" "${hits}"
fi
if hits="$(arch_read_production_config "${vendor}")"; then
  have=1
  judge vendor-url "production configuration names the API host of a hosted vendor" 1 "${vendor}" "" "" "${hits}"
fi
[ "${have}" -eq 1 ] || arch_fail vendor-url "the tree holds no production code or configuration, so nothing can be checked"

# inference-api-only/native-path: production code outside the engine adapters names an engine-native path as a whole path.
# The allowances longer-path and refusing-route are honored here: the path must end at the end of the line, at a quote, a space or
# another closing character, at a query string, or at a trailing slash that is itself followed by one of those, so /api/chatroom and
# /api/chat/history never match (longer-path); and a line that registers the path with Handle or HandleFunc is dropped, the path
# being served and not called (refusing-route).
term="[]?#\"'${bt}),;<>[:space:]]"
native="/api/(generate|chat|embed|embeddings)/?(${term}|\$)"
route='(^|[^A-Za-z0-9_])Handle(Func)?\('
adapters='^\./(operator/internal/engine/|accelerator-mcp/internal/engine/|placement-core/src/main/java/ai/kubemoot/agent/modelserver/OllamaModelControl\.java$)'
if hits="$(arch_read_production_code '/api/(generate|chat|embed|embeddings)')"; then
  judge native-path "production code outside the engine adapters names an engine-native path" 0 "${native}" "${route}" "${adapters}" "${hits}"
else
  arch_fail native-path "the tree holds no production code, so nothing can be checked"
fi

# inference-api-only/longer-path: allowed, never failed; honored in the pattern of native-path above.
# inference-api-only/refusing-route: allowed, never failed; honored in the drop pattern of native-path above.
# inference-api-only/our-names: allowed, never failed; honored by strip_ours in sdk-dependency and sdk-in-code above.
# inference-api-only/compatible-client: allowed, never failed; honored by the absence of the OpenAI-compatible clients from the SDK patterns above.

# inference-api-only/one-builder: the chat model pool exists and calls the builder of OpenAiChatModel, and no other production code
# calls the builder of OpenAiChatModel or OpenAiStreamingChatModel (naming the class, as a type or in an import, is not building one).
poolfile='\./agent-runtime/src/main/java/ai/kubemoot/agent/modelserver/ChatModelPool\.java'
if ! all="$(arch_read_production_code)"; then
  arch_fail one-builder "the tree holds no production code, so nothing can be checked"
else
  if ! grep -qE "^${poolfile}:" <<<"${all}"; then
    arch_fail one-builder "the chat model pool ${poolfile//\\/} does not exist"
  elif ! grep -qE "^${poolfile}:[0-9]+:.*OpenAiChatModel\.builder\(" <<<"${all}"; then
    arch_fail one-builder "the chat model pool does not call the builder of OpenAiChatModel"
  fi
  if hits="$(arch_read_production_code 'ChatModel\.builder\(')"; then
    judge one-builder "production code outside the chat model pool calls the builder of a chat model" 0 'OpenAi(Streaming)?ChatModel\.builder\(' "" "^${poolfile}\$" "${hits}"
  fi
fi

# inference-api-only/nothing-read: with no dependency file the rule fails with this case, and sdk-dependency is not judged (it was skipped above).
[ "${nodeps}" -eq 0 ] || arch_fail nothing-read "the tree holds no dependency file, so nothing was checked"
arch_done
