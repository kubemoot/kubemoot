#!/usr/bin/env bash
# Rule: pool-limits-never-stop-crews
# ADL: NEVER [pool-limits-never-stop-crews] the code of a Moot's pool, limits and budget stops, deletes, scales or suspends a crew, an agent or a Deployment that already runs, because a limit is passed or lowered, so a limit only decides what may form next
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: arch_read_production_code over the three pool files of the operator, judged by grep.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init pool-limits-never-stop-crews "${1:-}"

pool_files='operator/internal/controller/(moot_pool|moot_pool_status|moot_budget)\.go'

code=""
if ! code="$(arch_read_production_code)"; then code=""; fi
pool="$(grep -E "^\./${pool_files}:" <<<"${code}" || true)"

# report_hits <case> <what> <hits>: one failure per matching line.
report_hits() {
  local line
  while IFS= read -r line; do
    [ -n "${line}" ] && arch_fail "$1" "$2: ${line}"
  done <<<"$3"
}

# pool-limits-never-stop-crews/nothing-read: the tree holds no pool admission file, so nothing was checked.
if [ ! -f operator/internal/controller/moot_pool.go ]; then
  arch_fail nothing-read "the tree holds no pool admission file (operator/internal/controller/moot_pool.go), so nothing was checked"
else
  # pool-limits-never-stop-crews/deletes-a-workload: a delete call or a delete helper of a workload.
  # Removing a key of the budget meter (DeleteLimits, DeleteUsed, or anything on the Meter) is not deleting a workload.
  deletes="$(grep -iE '\.Delete(AllOf)?\(|\b(delete|remove|teardown)(Crew|Agent|Deployment|Workload)|\b(deleteCrewAgents|removeCrewAssets)\b' <<<"${pool}" | grep -v 'Meter\.' || true)"
  report_hits deletes-a-workload "a pool file deletes a workload" "${deletes}"

  # pool-limits-never-stop-crews/scales-or-suspends: replicas written, a scale call, a suspend, or a mark for retirement.
  changes="$(grep -E 'Replicas[^=]*[^=!<>]=[^=]|Replicas:|SetReplicas|\.Scale\(|Scale(Up|Down|To)\(|Suspend|Retire|Retiring|retire' <<<"${pool}" || true)"
  report_hits scales-or-suspends "a pool file scales, suspends or retires a workload" "${changes}"
fi
arch_done
