#!/usr/bin/env bash
# Rule: formation-off-unless-enabled
# ADL: ASSERT [formation-off-unless-enabled] a Moot forms no crew on its own unless its spec.crews.formation.enabled is true: the field defaults to false, an unset policy is read as formation off, and admission refuses first on that before it reads anything else
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: arch_read_production_code and arch_scan (kubebuilder markers are comments), judged by awk and grep over the pool types and the pool admission file.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init formation-off-unless-enabled "${1:-}"

types_path='operator/api/v1alpha1/moot_pool_types.go'
pool_path='operator/internal/controller/moot_pool.go'

# file_text <evidence> <path>: the lines of one file, without the evidence prefix.
file_text() {
  grep -F "./${2}:" <<<"${1}" | sed -E 's/^[^:]+:[0-9]+://' || true
}

# func_body <text> <name>: the function from its func line (a method or not) to its closing brace at column 0.
func_body() {
  awk -v name="$2" '$0 ~ "^func (\\([^)]*\\) )?" name "\\(" { on = 1 } on { print } on && /^}/ { exit }' <<<"$1"
}

code=""
if ! code="$(arch_read_production_code)"; then code=""; fi
types="$(file_text "${code}" "${types_path}")"
pool="$(file_text "${code}" "${pool_path}")"
# Comments are kept for the kubebuilder markers, which are comment lines.
marked="$(file_text "$(arch_scan '.' '' keep '*.go')" "${types_path}")"

# formation-off-unless-enabled/nothing-read: with no types file or no admission file nothing was checked, and the other cases are not judged.
if [ -z "${types}" ] || [ -z "${pool}" ]; then
  arch_fail nothing-read "the tree holds no ${types_path} or no ${pool_path}, so nothing can be checked"
  arch_done
  exit $?
fi

# formation-off-unless-enabled/default-on: the kubebuilder default of Enabled in MootFormation is true.
marker="$(awk '/^type MootFormation struct/ { on = 1 } on && /^[[:space:]]*$/ { m = "" } on && /\+kubebuilder:default=/ { m = $0 } on && /^[[:space:]]*Enabled[[:space:]]/ { print m; exit }' <<<"${marked}")"
if grep -qE 'default=true' <<<"${marker}"; then
  arch_fail default-on "the Enabled field of MootFormation in ${types_path} defaults to true: ${marker}"
fi
# formation-off-unless-enabled/default-on: EffectiveCrews gives FormationEnabled true only by copying Formation.Enabled.
effective="$(func_body "${types}" EffectiveCrews)"
if [ -z "${effective}" ]; then
  arch_fail default-on "EffectiveCrews is not in ${types_path}, so the default of FormationEnabled cannot be checked"
elif grep -qE 'FormationEnabled[[:space:]]*(:=|=|:)[[:space:]]*true' <<<"${effective}"; then
  arch_fail default-on "EffectiveCrews in ${types_path} gives FormationEnabled the value true"
fi

# formation-off-unless-enabled/not-checked-first: the first entry of formationChecks is checkFormationEnabled.
first="$(awk '/^var formationChecks/ { on = 1; next } on && NF { gsub(/[[:space:],]/, ""); print; exit }' <<<"${pool}")"
if [ "${first}" != checkFormationEnabled ]; then
  arch_fail not-checked-first "the first entry of formationChecks in ${pool_path} is '${first}', not checkFormationEnabled"
fi

# formation-off-unless-enabled/check-not-run, narrowed by the allowance formation-off-unless-enabled/shared-walk: AdmitFormation, or the shared walk runAdmission it hands formationChecks to, runs every check it is given and never leaves or skips one.
# walk_runs_all <text> <function> <list>: the function ranges over the list and never leaves or skips early.
walk_runs_all() {
  local body
  body="$(func_body "${1}" "${2}")"
  grep -qE "range[[:space:]]+${3}" <<<"${body}" || return 1
  ! grep -qE '(^|[^A-Za-z_])(continue|break)([^A-Za-z_]|$)' <<<"${body}"
}
admit="$(func_body "${pool}" AdmitFormation)"
if grep -qE 'runAdmission\([^)]*formationChecks[[:space:]]*\)' <<<"${admit}"; then
  if ! walk_runs_all "${pool}" runAdmission checks; then
    arch_fail check-not-run "runAdmission in ${pool_path} does not range over every check it is given, or skips or leaves the loop early"
  fi
elif ! walk_runs_all "${pool}" AdmitFormation formationChecks; then
  arch_fail check-not-run "AdmitFormation in ${pool_path} does not loop over formationChecks, or skips or leaves the loop early"
fi
arch_done
