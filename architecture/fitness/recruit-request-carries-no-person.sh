#!/usr/bin/env bash
# Rule: recruit-request-carries-no-person
# ADL: NEVER [recruit-request-carries-no-person] a request for help carries the person, the question or the brief: it carries ids, one sentence of purpose and the digest of the requester
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: arch_read_production_code over the generated bus contract, the request body of the bus package and the input of the request_help tool, judged by awk and grep.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init recruit-request-carries-no-person "${1:-}"

code=""
if ! code="$(arch_read_production_code)"; then code=""; fi

bus_path='operator/pkg/bus/zz_generated.bus.go'
ask_path='operator/pkg/bus/recruit_ask.go'
tool_path='crew-liaison/internal/liaison/recruit_help.go'
person_words='person|user|principal|email|token|question|brief|prompt|content|subject'

# file_text <path>: the production lines of one file with the path and line number cut off.
file_text() { grep -F "./$1:" <<<"${code}" | sed -E 's/^[^:]+:[0-9]+://' || true; }

# struct_fields <path> <type>: the field names and the wire names of one struct type, one "Name wire" per line.
struct_fields() {
  file_text "$1" | awk -v type="$2" '
    $0 ~ "^type " type " struct" { on = 1; next }
    on && /^}/ { exit }
    on && /json:"/ { name = $1; wire = $0; sub(/.*json:"/, "", wire); sub(/[,"].*/, "", wire); print name, wire }'
}

# named_for_a_person <fields>: the "Name wire" lines of the fields named for a person, the question, the brief or a credential.
named_for_a_person() { grep -iE "${person_words}" <<<"$1" || true; }

contract="$(struct_fields "${bus_path}" RecruitRequest)"

# recruit-request-carries-no-person/nothing-read: with no RecruitRequest type in the contract nothing was checked, and the other cases are not judged.
if [ -z "${contract}" ]; then
  arch_fail nothing-read "the tree holds no RecruitRequest type in ${bus_path}, so nothing can be checked"
  arch_done
  exit $?
fi

# recruit-request-carries-no-person/names-a-person-field: no field of the contract's type is named for a person, the question, the brief or a credential.
while read -r name wire; do
  [ -n "${name}" ] || continue
  arch_fail names-a-person-field "the RecruitRequest field ${name} (${wire}) in ${bus_path} is named for a person, the question, the brief or a credential"
done <<<"$(named_for_a_person "${contract}")"

# recruit-request-carries-no-person/tool-sends-more: every key of the body the tool posts to the door is a wire name of the contract's type.
ask="$(struct_fields "${ask_path}" RecruitAskRequest)"
if [ -z "${ask}" ]; then
  arch_fail tool-sends-more "the tree holds no RecruitAskRequest type in ${ask_path}, so the body the tool posts cannot be read"
fi
wire_names="$(awk '{ print $2 }' <<<"${contract}")"
while read -r name key; do
  [ -n "${key}" ] || continue
  if ! grep -qxF "${key}" <<<"${wire_names}"; then
    arch_fail tool-sends-more "RecruitAskRequest in ${ask_path} puts the key ${key} (${name}) on the wire, and the contract's RecruitRequest type does not have it"
  fi
done <<<"${ask}"

# recruit-request-carries-no-person/tool-takes-a-person-argument: no field of the tool's input is named for a person, the question, the brief or a credential.
input="$(struct_fields "${tool_path}" RequestHelpInput)"
if [ -z "${input}" ]; then
  arch_fail tool-takes-a-person-argument "the tree holds no RequestHelpInput type in ${tool_path}, so the input of the tool cannot be read"
fi
while read -r name wire; do
  [ -n "${name}" ] || continue
  arch_fail tool-takes-a-person-argument "the RequestHelpInput field ${name} (${wire}) in ${tool_path} is named for a person, the question, the brief or a credential"
done <<<"$(named_for_a_person "${input}")"
arch_done
