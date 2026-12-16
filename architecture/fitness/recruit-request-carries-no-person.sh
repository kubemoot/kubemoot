#!/usr/bin/env bash
# Rule: recruit-request-carries-no-person
# ADL: NEVER [recruit-request-carries-no-person] a request for help carries the person, the question or the brief: it carries ids, one sentence of purpose and the digest of the requester
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: arch_read_production_code over the generated bus contract and RecruitRequest of the agent runtime, judged by awk and grep.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init recruit-request-carries-no-person "${1:-}"

code=""
if ! code="$(arch_read_production_code)"; then code=""; fi

bus_path='operator/pkg/bus/zz_generated.bus.go'
java_path='agent-runtime/src/main/java/ai/kubemoot/agent/nats/RecruitRequest.java'

# file_text <path>: the production lines of one file with the path and line number cut off.
file_text() { grep -F "./$1:" <<<"${code}" | sed -E 's/^[^:]+:[0-9]+://' || true; }

# struct_fields: the field names and the wire names of the RecruitRequest type of the contract, one "Name wire" per line.
struct_fields() {
  file_text "${bus_path}" | awk '
    /^type RecruitRequest struct/ { on = 1; next }
    on && /^}/ { exit }
    on && /json:"/ { name = $1; wire = $0; sub(/.*json:"/, "", wire); sub(/[,"].*/, "", wire); print name, wire }'
}
fields="$(struct_fields)"

# recruit-request-carries-no-person/nothing-read: with no RecruitRequest type in the contract nothing was checked, and the other cases are not judged.
if [ -z "${fields}" ]; then
  arch_fail nothing-read "the tree holds no RecruitRequest type in ${bus_path}, so nothing can be checked"
  arch_done
  exit $?
fi

# recruit-request-carries-no-person/names-a-person-field: no field is named for a person or for the question, the brief or a credential.
while read -r name wire; do
  [ -n "${name}" ] || continue
  if grep -qiE 'person|user|principal|email|token|question|brief|prompt|content|subject' <<<"${name} ${wire}"; then
    arch_fail names-a-person-field "the RecruitRequest field ${name} (${wire}) in ${bus_path} is named for a person, the question, the brief or a credential"
  fi
done <<<"${fields}"

# recruit-request-carries-no-person/runtime-sends-more: every key the runtime puts on the wire is a wire name of the contract's type.
wire_names="$(awk '{ print $2 }' <<<"${fields}")"
while read -r key; do
  [ -n "${key}" ] || continue
  if ! grep -qxF "${key}" <<<"${wire_names}"; then
    arch_fail runtime-sends-more "RecruitRequest in ${java_path} puts the key ${key} on the wire, and the contract's RecruitRequest type does not have it"
  fi
done < <(file_text "${java_path}" | grep -oE '\.put\("[A-Za-z]+"' | sed -E 's/\.put\("//; s/"$//' || true)
arch_done
