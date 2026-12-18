#!/usr/bin/env bash
# Rule: scheduling-policy-by-crew-reference
# ADL: NEVER [scheduling-policy-by-crew-reference] a scheduling policy names a crew, or code finds the policy that governs a crew anywhere but in the resolver: the spec of a CrewSchedulingPolicy has no crew field, a Crew names its policy in spec.schedulingPolicyRef, and the operator turns that name, the archetype default and the install default into one policy in the resolver, which the scheduler, the fitness realm, the Crew condition SchedulingPolicyResolved and the policy controller all call
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: arch_read_production_code, arch_read_chart_files and arch_read_production_config, judged by grep and awk.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init scheduling-policy-by-crew-reference "${1:-}"

resolver='./operator/internal/controller/scheduling_policy_resolve.go'
policy_type='./operator/api/v1alpha1/crewschedulingpolicy_types.go'
chart='./operator/chart/kubemoot-operator/templates/scheduling-crew.yaml'
views='./dashboard/src/lib/kind-views.ts'
view_component='./dashboard/src/lib/components/resources/SchedulingPolicyDescription.svelte'
# The resolver and the files that only ask which crews name a policy (the field index and the requeue of a changed policy).
members='^\./operator/internal/controller/(scheduling_policy_resolve|csp_propagation|crewschedulingpolicy_controller)\.go:'
operator_code='^\./operator/(internal|cmd|pkg)/'

# Each line of the evidence ($2) is reported under the case ($1), with what it does ($3).
report_lines() {
  local case_id="$1" found="$2" what="$3" line
  while IFS= read -r line; do
    [ -n "${line}" ] || continue
    arch_fail "${case_id}" "${line%%:*} ${what}: ${line#*:*:}"
  done <<<"${found}"
}

# The lines of the evidence ($1) that come from the file ($2).
lines_of() { grep -F "${2}:" <<<"${1}" || true; }

# scheduling-policy-by-crew-reference/policy-names-crew: a CrewRef field in the policy type, or a crewRef key in the scheduling crew chart.
check_policy_names_crew() {
  local code="$1" charts found
  found="$(lines_of "${code}" "${policy_type}" | grep -E '(^|[^A-Za-z0-9_])CrewRef([^A-Za-z0-9_]|$)' || true)"
  report_lines policy-names-crew "${found}" "gives the policy a field that names a crew"
  charts="$(arch_read_chart_files; arch_read_production_config)" || charts=""
  found="$(lines_of "${charts}" "${chart}" | grep -E '(^|[^A-Za-z0-9_])crewRef([^A-Za-z0-9_]|$)' || true)"
  report_lines policy-names-crew "${found}" "renders a crewRef key in a CrewSchedulingPolicy"
}

# scheduling-policy-by-crew-reference/found-outside-resolver: a read of a Crew's SchedulingPolicyRef, or a list of policies picked by name or label,
# in the operator outside the resolver and the membership files.
# scheduling-policy-by-crew-reference/references-allowed: the membership files are skipped, and so is a comparison of one SchedulingPolicyRef with another.
check_found_outside() {
  local code="$1" ops found listers f
  ops="$(grep -E "${operator_code}" <<<"${code}" | grep -vE "${members}" || true)"
  found="$(grep -E '\.SchedulingPolicyRef([^A-Za-z0-9_]|$)' <<<"${ops}" |
    grep -vE 'SchedulingPolicyRef[[:space:]]*(!=|==)[[:space:]]*[A-Za-z0-9_.]*SchedulingPolicyRef' || true)"
  report_lines found-outside-resolver "${found}" "reads a Crew's SchedulingPolicyRef to get a policy instead of asking the resolver"
  listers="$(grep -E 'CrewSchedulingPolicyList' <<<"${ops}" | cut -d: -f1 | sort -u || true)"
  while IFS= read -r f; do
    [ -n "${f}" ] || continue
    found="$(lines_of "${ops}" "${f}" | grep -E '(\.Name[[:space:]]*(==|!=)|(==|!=)[[:space:]]*[A-Za-z0-9_.()]*Name\b|Labels(\(\))?(\[|\.Get)|GetLabels\(\))' |
      grep -iE 'polic|(^|[^A-Za-z0-9_])(p|pol|csp)(\[[a-z]+\])?\.' || true)"
    report_lines found-outside-resolver "${found}" "picks a policy of a list for a crew by name or label instead of asking the resolver"
  done <<<"${listers}"
}

# scheduling-policy-by-crew-reference/archetype-default-outside-resolver: a read of the scheduling block of a CrewArchetype outside the resolver.
check_archetype_default() {
  local code="$1" found
  found="$(grep -E "${operator_code}" <<<"${code}" | grep -vE "^${resolver}:" |
    grep -E '[Aa]rch[A-Za-z0-9_]*(\(\))?\.(Spec\.)?Scheduling([^A-Za-z0-9_]|$)' || true)"
  report_lines archetype-default-outside-resolver "${found}" "reads the scheduling block of a CrewArchetype instead of asking the resolver"
}

# scheduling-policy-by-crew-reference/view-reads-crew-of-policy: a crewRef in the dashboard view of a CrewSchedulingPolicy.
# scheduling-policy-by-crew-reference/references-allowed: a view that shows a Crew's schedulingPolicyRef is not a crewRef and is honored.
check_view() {
  local code="$1" block found
  block="$(lines_of "${code}" "${views}" |
    awk '/^[^:]+:[0-9]+:[[:space:]]*(export )?const schedulingPolicy[: ]/ {on=1} on {print} on && /^[^:]+:[0-9]+:[[:space:]]*};?[[:space:]]*$/ {exit}')"
  found="$(grep -E '(^|[^A-Za-z0-9_])crewRef([^A-Za-z0-9_]|$)' <<<"${block}" || true)"
  report_lines view-reads-crew-of-policy "${found}" "shows a crew read from the policy"
  found="$(lines_of "${code}" "${view_component}" | grep -E '(^|[^A-Za-z0-9_])crewRef([^A-Za-z0-9_]|$)' || true)"
  report_lines view-reads-crew-of-policy "${found}" "shows a crew read from the policy"
}

# scheduling-policy-by-crew-reference/nothing-read: without the resolver nothing was checked, and no other case is judged.
if ! code="$(arch_read_production_code)" || [ "$(grep -cF "${resolver}:" <<<"${code}")" -eq 0 ]; then
  arch_fail nothing-read "the tree holds no scheduling_policy_resolve.go, the resolver, so nothing was checked"
else
  check_policy_names_crew "${code}"
  check_found_outside "${code}"
  check_archetype_default "${code}"
  check_view "${code}"
fi
arch_done
