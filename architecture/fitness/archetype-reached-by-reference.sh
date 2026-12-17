#!/usr/bin/env bash
# Rule: archetype-reached-by-reference
# ADL: NEVER [archetype-reached-by-reference] code reaches an archetype by any way but the Moot's and the Crew's spec.archetype: the operator names the archetype a Moot or a Crew runs on in the resolver only, and no other resource, label or annotation carries an archetype name that code reads to decide which archetype applies
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: arch_read_production_code and arch_read_production_config, judged by grep.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init archetype-reached-by-reference "${1:-}"

resolver='./operator/internal/controller/archetype_resolve.go'
readers='^\./operator/internal/(controller/(archetype_resolve|crewarchetype_controller|mootarchetype_controller)\.go|webhook/promptmodule_webhook\.go):'
api_types='^\./operator/api/'
kind='(Crew|Moot)Archetype(List)?'

# Each line of the evidence ($2) is reported under the case ($1), with what it does ($3).
report_lines() {
  local case_id="$1" found="$2" what="$3" line
  while IFS= read -r line; do
    [ -n "${line}" ] || continue
    arch_fail "${case_id}" "${line%%:*} ${what}: ${line#*:*:}"
  done <<<"${found}"
}

# archetype-reached-by-reference/policy-names-archetype: a field called archetypeRef or ArchetypeRef, in code or configuration.
check_policy_field() {
  local code="$1" config found
  config="$(arch_read_production_config)" || config=""
  found="$(printf '%s\n%s\n' "${code}" "${config}" | grep -E '(^|[^A-Za-z0-9_])archetypeRef([^A-Za-z0-9_]|$)' || true)"
  report_lines policy-names-archetype "${found}" "names an archetype reference of a CrewSchedulingPolicy"
}

# archetype-reached-by-reference/fetched-outside-resolver: an empty archetype, or a list of them, made in the operator outside the readers.
# The API types that register the kinds, a controller watch (For, Owns, Watches, or the bare argument of one) make nothing to fill, so they are honored.
check_fetched() {
  local code="$1" found
  found="$(grep -E '^\./operator/' <<<"${code}" | grep -vE "${readers}|${api_types}" |
    grep -E "${kind}\\{|new\\([A-Za-z0-9_.]*${kind}\\)|var [A-Za-z0-9_]+ \\*?[A-Za-z0-9_.]*${kind}\$" |
    grep -vE 'Register\(|registerTypes\(|For\(|Owns\(|Watches\(|:[[:space:]]*&[A-Za-z0-9_.]+\{\},$' || true)"
  report_lines fetched-outside-resolver "${found}" "makes an archetype to fill from the cluster instead of asking the resolver"
}

# archetype-reached-by-reference/references-allowed: spec.archetype read in the resolver and the kubemoot.ai/archetype label of a PromptModule
# match neither pattern above, so they are honored.
# archetype-reached-by-reference/nothing-read: without the resolver nothing was checked, and no other case is judged.
if ! code="$(arch_read_production_code)" || [ "$(grep -cF "${resolver}:" <<<"${code}")" -eq 0 ]; then
  arch_fail nothing-read "the tree holds no archetype_resolve.go, the resolver, so nothing was checked"
else
  check_policy_field "${code}"
  check_fetched "${code}"
fi
arch_done
