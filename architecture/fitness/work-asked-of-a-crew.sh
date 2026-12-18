#!/usr/bin/env bash
# Rule: work-asked-of-a-crew
# ADL: NEVER [work-asked-of-a-crew] a Kubemoot resource names an Agent for the operator to call: the operator sends work to a crew through its Moot's door and never to an Agent's own endpoint
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: arch_read_production_code, arch_read_chart_files and arch_read_production_config over the API types, the operator code and the operator chart, judged by grep.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init work-asked-of-a-crew "${1:-}"

types_dir='operator/api/v1alpha1'
chart_dir='operator/chart'
policy_types="${types_dir}/mcpqualitypolicy_types.go"

code=""
if ! code="$(arch_read_production_code)"; then code=""; fi

# in_dir <dir>: the lines of the code read that stand in the directory, as ./path:line:text.
in_dir() { grep -E "^\./$1/" <<<"${code}" || true; }

# report <case> <message>: one failure for each line on stdin.
report() {
  local case_id="$1" message="$2" line
  while IFS= read -r line; do
    [ -n "${line}" ] || continue
    arch_fail "${case_id}" "${line%%:*}:$(cut -d: -f2 <<<"${line}") ${message}: $(cut -d: -f3- <<<"${line}" | sed -E 's/^[[:space:]]+//')"
  done
}

# field_lines <name>: the lines of the API types that declare a field called name (its Go name or its json tag).
field_lines() {
  in_dir "${types_dir}" | grep -iE "^[^:]+:[0-9]+:[[:space:]]*$1[[:space:]]|json:\"$1[\",]" || true
}

# work-asked-of-a-crew/nothing-read: with no policy types file nothing was checked, and the other cases are not judged.
if ! grep -qF "./${policy_types}:" <<<"${code}"; then
  arch_fail nothing-read "the tree holds no ${policy_types}, so nothing was checked"
  arch_done
  exit $?
fi

# work-asked-of-a-crew/type-names-agent: no field of the API types is called agentRef or AgentRef.
field_lines agentRef | report type-names-agent "declares a field that names one Agent to be called"

# work-asked-of-a-crew/type-holds-agent-address: no field of the API types is called agentEndpoint or AgentEndpoint.
field_lines agentEndpoint | report type-holds-agent-address "declares a field that holds the address of one Agent to be called"

# work-asked-of-a-crew/chart-names-agent: no template or values file of the operator chart sets a key called agentRef.
chart=""
if ! chart="$(arch_read_chart_files '^[[:space:]]*"?agentRef"?[[:space:]]*:')"; then chart=""; fi
if ! config="$(arch_read_production_config '^[[:space:]]*"?agentRef"?[[:space:]]*:')"; then config=""; fi
{ echo "${chart}"; echo "${config}"; } | grep -E "^\./${chart_dir}/" | sort -u | report chart-names-agent "sets a key that names one Agent to be called"

# work-asked-of-a-crew/operator-calls-an-agent: production code of the operator reads the Status.Endpoint of an Agent object.
# work-asked-of-a-crew/agent-publishes-its-endpoint: an assignment to the Status.Endpoint of an Agent is allowed, so only a read counts.
agent_status='[A-Za-z0-9_]*agent[A-Za-z0-9_]*(\[[^]]*\])?\.Status\.Endpoint'
{ in_dir operator/internal; in_dir operator/cmd; } | grep -iE "${agent_status}" |
  grep -ivE "${agent_status}[[:space:]]*=([^=]|$)" |
  report operator-calls-an-agent "reads the endpoint of an Agent, so it reaches the agent without its crew's door"
arch_done
