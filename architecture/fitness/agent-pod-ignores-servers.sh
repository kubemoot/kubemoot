#!/usr/bin/env bash
# Rule: agent-pod-ignores-servers
# ADL: NEVER [agent-pod-ignores-servers] an agent's pod template carries a value that follows which ModelServers exist: the operator writes the model choice, the bound model and endpoint of each phase, the engine type, the ranked candidates and the preferFaster weights, to the model binding in the agent's policy ConfigMap and never to the pod's labels or annotations, and the pod's environment holds it only as a seed set once when the Deployment is created and then read back from the existing Deployment, so a runtime that does not read the binding yet still has a model, and the agent runtime reads the binding through ModelBinding when a call needs it
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: arch_read_production_code (comments already dropped), judged by grep and awk over the lines of the pod builder, the binding files and the agent runtime.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init agent-pod-ignores-servers "${1:-}"

binding_files='^\./operator/internal/controller/(agent_held_picks|agent_candidates)\.go:'
builder='operator/internal/controller/agent_controller.go'
binding_readers='^\./agent-runtime/src/main/java/ai/kubemoot/agent/(modelserver/ModelBinding|config/AgentProperties)\.java:'

# of <path-regex> <lines>: the evidence lines whose path matches.
of() { grep -E "$1" <<<"$2" || true; }

# text_of <lines>: the text of each evidence line, without its ./path:line: prefix.
text_of() { sed -E 's#^[^:]*:[0-9]+:##' <<<"$1"; }

# report <case> <what> <lines>: one failure per evidence line.
report() {
  local line
  while IFS= read -r line; do
    [[ -n "${line}" ]] && arch_fail "$1" "$2: ${line}"
  done <<<"$3"
}

# signature_of <function> <text>: the signature of a Go function (its lines up to the opening brace).
signature_of() {
  awk -v fn="$1" '
    !on && $0 ~ ("^func (\\([^)]*\\) )?" fn "\\(") { on = 1 }
    on { print }
    on && /\{[[:space:]]*$/ { exit }' <<<"$2"
}

if ! all="$(arch_read_production_code)"; then
  # shellcheck disable=SC2154 # ARCH_CASES is set by arch_init
  for c in ${ARCH_CASES}; do
    case "${c}" in other-env) ;; *) arch_fail "${c}" "the tree holds no production code, so nothing can be checked" ;; esac
  done
  arch_done
fi
operator="$(of '^\./operator/' "${all}")"
runtime="$(of '^\./agent-runtime/' "${all}")"
builder_lines="$(of "^\./${builder}:" "${all}")"
builder_text="$(text_of "${builder_lines}")"

# agent-pod-ignores-servers/model-env: the operator outside the binding files names an environment variable of the model choice.
# The allowance other-env is honored: KUBEMOOT_MODEL_TEMPERATURE, _MAX_TOKENS, _THINK and _TIMEOUT match no name below.
names='KUBEMOOT_(MODEL_(MODEL|ENDPOINT|SERVER)|TRIAGE_MODEL_(MODEL_ID|ENDPOINT))([^A-Z0-9_]|$)|KUBEMOOT_MODEL_(CANDIDATES|PREFER_FASTER)_'
if [[ -z "${operator}" ]]; then
  arch_fail model-env "the tree holds no production code of the operator, so nothing can be checked"
else
  hits="$(grep -vE "${binding_files}" <<<"${operator}" | grep -E "${names}" || true)"
  report model-env "production code of the operator outside the binding files names an environment variable of the model choice" "${hits}"
fi

# agent-pod-ignores-servers/pod-env-builder: baseAgentEnvVars and buildEnvVars take a model pick, or a file other than the binding files
# calls a function that renders the choice as environment variables.
if [[ -z "${builder_lines}" ]]; then
  arch_fail pod-env-builder "${builder} is missing, so nothing can be checked"
else
  for fn in baseAgentEnvVars buildEnvVars; do
    sig="$(signature_of "${fn}" "${builder_text}")"
    if [[ "${sig}" == *modelPick* ]]; then
      arch_fail pod-env-builder "${builder}: ${fn} takes a model pick, so the pod environment would follow the servers"
    fi
  done
fi
callers="$(grep -vE "${binding_files}" <<<"${operator}" | grep -E '(modelBindingEnvVars|candidateEnvVars|modelBindingValues)\(' | grep -vE ':[0-9]+:func ' || true)"
report pod-env-builder "a file other than the binding files renders the model choice as environment variables" "${callers}"

# agent-pod-ignores-servers/pod-labels: podLabels takes a model pick.
if [[ -z "${builder_lines}" ]]; then
  arch_fail pod-labels "${builder} is missing, so nothing can be checked"
elif sig="$(signature_of podLabels "${builder_text}")"; [[ "${sig}" == *modelPick* ]]; then
  arch_fail pod-labels "${builder}: podLabels takes a model pick, so the pod labels would follow the servers"
fi

# agent-pod-ignores-servers/seed-follows-servers: the pod builder names seedPicks and calls modelSeedEnvVars.
if [[ -z "${builder_lines}" ]]; then
  arch_fail seed-follows-servers "${builder} is missing, so nothing can be checked"
else
  grep -qE '(^|[^A-Za-z0-9_])seedPicks\(' <<<"${builder_text}" || arch_fail seed-follows-servers "${builder} does not name seedPicks"
  grep -qE '(^|[^A-Za-z0-9_])modelSeedEnvVars\(' <<<"${builder_text}" || arch_fail seed-follows-servers "${builder} does not call modelSeedEnvVars"
fi

# agent-pod-ignores-servers/binding-unwritten: the pod builder names keyModelBinding.
if [[ -z "${builder_lines}" ]]; then
  arch_fail binding-unwritten "${builder} is missing, so nothing can be checked"
else
  grep -qE '(^|[^A-Za-z0-9_])keyModelBinding([^A-Za-z0-9_]|$)' <<<"${builder_text}" || arch_fail binding-unwritten "${builder} does not name keyModelBinding"
fi

# agent-pod-ignores-servers/runtime-reads-env: the agent runtime outside the binding reader reads the model choice from its configuration.
# The configured model name is not judged here (model-call-never-uses-default-name).
if [[ -z "${runtime}" ]]; then
  arch_fail runtime-reads-env "the tree holds no production code of the agent runtime, so nothing can be checked"
else
  reads='model\(\)[[:space:]]*\.[[:space:]]*(endpoint|server)\(|triageModel\(\)[[:space:]]*\.[[:space:]]*(endpoint|modelId)\('
  hits="$(grep -vE "${binding_readers}" <<<"${runtime}" | grep -E "${reads}" || true)"
  report runtime-reads-env "production code of the agent runtime reads the model choice from the runtime's configuration" "${hits}"
fi

# agent-pod-ignores-servers/other-env: allowed, never failed; honored in the names pattern of model-env above.
arch_done
