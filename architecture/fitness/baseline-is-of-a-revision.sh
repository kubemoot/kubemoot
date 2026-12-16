#!/usr/bin/env bash
# Rule: baseline-is-of-a-revision
# ADL: NEVER [baseline-is-of-a-revision] a crew definition is formed from a fitness baseline measured on another revision of it, because a baseline of a name says nothing of the definition it was measured on
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: arch_read_production_code over the pool file and the CrewFitnessSuite controller, judged by awk and grep.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init baseline-is-of-a-revision "${1:-}"

code=""
if ! code="$(arch_read_production_code)"; then code=""; fi

pool_path='operator/internal/controller/moot_pool.go'
suite_path='operator/internal/controller/crewfitnesssuite_controller.go'
pool="$(grep -F "./${pool_path}:" <<<"${code}" | sed -E 's/^[^:]+:[0-9]+://' || true)"
suite="$(grep -F "./${suite_path}:" <<<"${code}" | sed -E 's/^[^:]+:[0-9]+://' || true)"

# baseline-is-of-a-revision/nothing-read: with no pool file in the tree nothing was checked, and the other cases are not judged.
if [ -z "${pool}" ]; then
  arch_fail nothing-read "the tree holds no ${pool_path}, so nothing can be checked"
  arch_done
  exit $?
fi

# body_of <function>: the lines of the named function of the pool file, up to its closing brace.
body_of() { FN="$1" awk '$0 ~ "^func " ENVIRON["FN"] "\\(" { on = 1 } on { print } on && /^}/ { exit }' <<<"${pool}"; }

# baseline-is-of-a-revision/baseline-compared-by-name: fitnessBaseline takes the revision.
if [ "$(grep -cE '^func fitnessBaseline\(.*revision string' <<<"${pool}" || true)" -eq 0 ]; then
  arch_fail baseline-compared-by-name "fitnessBaseline in ${pool_path} takes no revision"
fi

# baseline-is-of-a-revision/suite-does-not-record-the-revision: the suite controller sets Status.CrewRevision.
if [ "$(grep -cE 'Status\.CrewRevision[[:space:]]*=' <<<"${suite}" || true)" -eq 0 ]; then
  arch_fail suite-does-not-record-the-revision "${suite_path} never sets the crew revision on the status of a suite it starts"
fi

# baseline-is-of-a-revision/check-ignores-staleness: checkDefinitionBaseline refuses the stale state.
if [ "$(body_of checkDefinitionBaseline | grep -c 'baselineStale' || true)" -eq 0 ]; then
  arch_fail check-ignores-staleness "checkDefinitionBaseline in ${pool_path} does not refuse a stale baseline"
fi
arch_done
