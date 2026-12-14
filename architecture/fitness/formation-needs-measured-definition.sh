#!/usr/bin/env bash
# Rule: formation-needs-measured-definition
# ADL: ASSERT [formation-needs-measured-definition] a Moot forms a crew only from a crew definition that has a fitness baseline, a CrewFitnessSuite of that crew that has completed with at least one iteration, and a definition with none is refused
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: arch_read_production_code, judged by awk and grep over the pool admission file.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init formation-needs-measured-definition "${1:-}"

pool_path='operator/internal/controller/moot_pool.go'

# func_body <text> <name>: the function from its func line (a method or not) to its closing brace at column 0.
func_body() {
  awk -v name="$2" '$0 ~ "^func (\\([^)]*\\) )?" name "\\(" { on = 1 } on { print } on && /^}/ { exit }' <<<"$1"
}

code=""
if ! code="$(arch_read_production_code)"; then code=""; fi
pool="$(grep -F "./${pool_path}:" <<<"${code}" | sed -E 's/^[^:]+:[0-9]+://' || true)"
# nothing-read: a tree with no pool admission file, or a file with no admission code (no formationChecks list and no AdmitFormation),
# fails with this case alone, and the other cases are not judged.
if ! grep -qE '^(var formationChecks|func AdmitFormation\()' <<<"${pool}"; then
  arch_fail nothing-read "the tree holds no admission of a formation in ${pool_path}, so nothing can be checked"
  arch_done
  exit $?
fi

# baseline-check-missing: the formationChecks list names checkDefinitionBaseline.
checks="$(awk '/^var formationChecks/ { on = 1; next } on && /^}/ { exit } on { print }' <<<"${pool}")"
if ! grep -qE '(^|[^A-Za-z_])checkDefinitionBaseline([^A-Za-z_]|$)' <<<"${checks}"; then
  arch_fail baseline-check-missing "the formationChecks list in ${pool_path} does not name checkDefinitionBaseline"
fi

# baseline-not-a-finished-suite: a suite is a baseline only when its Phase is Completed and its IterationsCompleted is at least one,
# and a suite counts for a crew only when it names the crew in CrewRef.
suite="$(func_body "${pool}" suiteRecordsBaseline)"
if [ -z "${suite}" ]; then
  arch_fail baseline-not-a-finished-suite "suiteRecordsBaseline is not in ${pool_path}, so the test of a finished suite cannot be checked"
else
  grep -qE 'Phase[[:space:]]*(!=|==)[[:space:]]*[A-Za-z0-9_.]*CrewFitnessSuitePhaseCompleted' <<<"${suite}" ||
    arch_fail baseline-not-a-finished-suite "suiteRecordsBaseline in ${pool_path} does not test that the Phase is CrewFitnessSuitePhaseCompleted"
  grep -qE 'IterationsCompleted[[:space:]]*(<[[:space:]]*1|<=[[:space:]]*0|==[[:space:]]*0|>=[[:space:]]*1|>[[:space:]]*0)' <<<"${suite}" ||
    arch_fail baseline-not-a-finished-suite "suiteRecordsBaseline in ${pool_path} does not test that IterationsCompleted is at least one"
fi
has="$(func_body "${pool}" hasFitnessBaseline)"
if [ -z "${has}" ]; then
  arch_fail baseline-not-a-finished-suite "hasFitnessBaseline is not in ${pool_path}, so its match on the crew cannot be checked"
elif ! grep -qE 'Spec\.CrewRef[[:space:]]*==' <<<"${has}"; then
  arch_fail baseline-not-a-finished-suite "hasFitnessBaseline in ${pool_path} counts a suite that does not name the crew in CrewRef"
fi
arch_done
