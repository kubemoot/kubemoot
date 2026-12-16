#!/usr/bin/env bash
# Rule: agent-lifecycle-create-delete-only
# ADL: NEVER [agent-lifecycle-create-delete-only] the operator scales an Agent's workload to zero, suspends, wakes or packs agents: an Agent is created, and later deleted
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: arch_read_production_code over the Agent and Recruitment controller files and the AgentSpec type, judged by awk and grep.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init agent-lifecycle-create-delete-only "${1:-}"

code=""
if ! code="$(arch_read_production_code)"; then code=""; fi

types_path='operator/api/v1alpha1/agent_types.go'
controller_dir='operator/internal/controller'

# file_text <path>: the production lines of one file with the path and line number cut off.
file_text() { grep -F "./$1:" <<<"${code}" | sed -E 's/^[^:]+:[0-9]+://' || true; }

# agent_spec_fields: the field names of the AgentSpec type, one per line.
agent_spec_fields() {
  file_text "${types_path}" | awk '
    /^type AgentSpec struct/ { on = 1; next }
    on && /^}/ { exit }
    on && /json:"/ { print $1 }'
}

# controller_lines: the lines of the Go files named agent_ or recruitment_ in the controller directory, with their path.
controller_lines() { grep -E "^\./${controller_dir}/(agent|recruitment)_[A-Za-z0-9_]+\.go:" <<<"${code}" || true; }

# agent-lifecycle-create-delete-only/nothing-read: with no AgentSpec file nothing was checked, and the other cases are not judged.
if [ -z "$(file_text "${types_path}")" ]; then
  arch_fail nothing-read "the tree holds no ${types_path}, so nothing can be checked"
  arch_done
  exit $?
fi

# agent-lifecycle-create-delete-only/replicas-set-to-zero: no line of those files sets a replica count to zero.
zeroed="$(controller_lines | grep -iE 'Replicas[A-Za-z]*[[:space:]]*(:=|=|:)[[:space:]]*(ptr\.To\()?(int32\()?0\)*[[:space:]]*,?[[:space:]]*$' || true)"
while IFS= read -r line; do
  [ -n "${line}" ] || continue
  arch_fail replicas-set-to-zero "${line%%:*} sets a replica count to zero: ${line#*:*:}"
done <<<"${zeroed}"

# agent-lifecycle-create-delete-only/sleep-field-on-the-agent-spec: no field of AgentSpec is named for sleeping, suspending, pausing, waking or hibernating.
while read -r name; do
  [ -n "${name}" ] || continue
  arch_fail sleep-field-on-the-agent-spec "the AgentSpec field ${name} in ${types_path} is named for sleeping, suspending, pausing, waking or hibernating"
done <<<"$(agent_spec_fields | grep -iE 'sleep|suspend|paus|wake|hibernat' || true)"
arch_done
