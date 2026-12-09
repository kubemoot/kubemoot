#!/usr/bin/env bash
# Rule: agent-pod-ignores-servers
# ADL: NEVER [agent-pod-ignores-servers] an agent's pod template carries a value that follows which ModelServers exist: the operator writes the model choice, the bound model and endpoint of each phase, the engine type, the ranked candidates and the preferFaster weights, to the model binding in the agent's policy ConfigMap and never to the pod's labels or annotations, and the pod's environment holds it only as a seed set once when the Deployment is created and then read back from the existing Deployment, so a runtime that does not read the binding yet still has a model, and the agent runtime reads the binding through ModelBinding when a call needs it
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: grep over the production-code reader (the operator's controller files and the agent runtime's sources).
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init agent-pod-ignores-servers "${1:-}"
controller=./operator/internal/controller
builder="${controller}/agent_controller.go"
binding_files="${controller}/agent_held_picks.go ${controller}/agent_candidates.go"
reader_files='ModelBinding\.java|AgentProperties\.java'
choice_env='KUBEMOOT_(MODEL_MODEL|MODEL_ENDPOINT|MODEL_SERVER|TRIAGE_MODEL_MODEL_ID|TRIAGE_MODEL_ENDPOINT|MODEL_CANDIDATES_[A-Z_]*|MODEL_PREFER_FASTER_[A-Z_]*)'

code="$(arch_read_production_code)" || code=""
if [ -z "${code}" ]; then
  arch_fail "the tree holds no production code, so nothing can be checked"
  arch_done
fi

# in_files <evidence> <paths>: the evidence lines of the named files, a path per word.
in_files() {
  local p
  for p in $2; do awk -v p="${p}:" 'index($0, p) == 1' <<<"$1"; done
}

# not_in_files <evidence> <paths>: the evidence lines of every other file.
not_in_files() {
  local keep="$1" p
  for p in $2; do keep="$(awk -v p="${p}:" 'index($0, p) != 1' <<<"${keep}")"; done
  printf '%s\n' "${keep}"
}

# report <case> <what> <lines>: one failure per non-empty line.
report() {
  local line
  while IFS= read -r line; do
    [ -n "${line}" ] && arch_fail "$1" "$2: ${line}"
  done <<<"$3"
}

# model-env (and other-env, an allowance): a controller file outside the binding files names a variable of the model choice.
# Other settings of the model, such as the temperature, never match the list, so they are not judged.
operator_code="$(grep -E '^\./operator/internal/controller/' <<<"${code}" || true)"
names="$(grep -E "${choice_env}" <<<"${operator_code}" || true)"
report model-env "an environment variable of the model choice is named outside the binding files" "$(not_in_files "${names}" "${binding_files}")"

# pod-env-builder: the pod's environment builders take a pick, or a file outside the binding files renders the choice as variables.
builder_lines="$(in_files "${code}" "${builder}")"
report pod-env-builder "an environment builder of the pod takes a model pick" \
  "$(grep -E 'func .*(baseAgentEnvVars|buildEnvVars)\(.*modelPick' <<<"${builder_lines}" || true)"
renders="$(grep -E '(modelBindingEnvVars|candidateEnvVars|modelBindingValues)\(' <<<"${operator_code}" | grep -vE '\bfunc\b' || true)"
report pod-env-builder "the model choice is rendered as environment variables outside the binding files" \
  "$(not_in_files "${renders}" "${binding_files}")"

# pod-labels: the labels of the pod template take a pick.
report pod-labels "the labels of the pod template take a model pick" \
  "$(grep -E 'func podLabels\(.*modelPick' <<<"${builder_lines}" || true)"

# seed-follows-servers: the pod builder names seedPicks and calls modelSeedEnvVars.
grep -q 'seedPicks(' <<<"${builder_lines}" ||
  arch_fail seed-follows-servers "${builder} does not name seedPicks, so its model seed is not read back from the existing Deployment"
grep -q 'modelSeedEnvVars(' <<<"${builder_lines}" ||
  arch_fail seed-follows-servers "${builder} does not call modelSeedEnvVars, so it does not render the seed"

# binding-unwritten: the pod builder names keyModelBinding.
if [ -z "${builder_lines}" ]; then
  arch_fail binding-unwritten "${builder} is missing, so nothing can be checked"
elif ! grep -q 'keyModelBinding' <<<"${builder_lines}"; then
  arch_fail binding-unwritten "${builder} does not name keyModelBinding, so it does not write the model binding to the policy ConfigMap"
fi

# runtime-reads-env: the agent runtime reads the choice from its configuration anywhere but the binding reader.
reads="$(grep -E '^\./agent-runtime/' <<<"${code}" | grep -E '\.(model|triageModel)\(\)\.(endpoint|server|modelId)\(\)' || true)"
report runtime-reads-env "the model choice is read from the configuration, not through ModelBinding" \
  "$(grep -vE "/(${reader_files}):" <<<"${reads}" || true)"
arch_done
