#!/usr/bin/env bash
# Rule: budget-refusal-is-explicit
# ADL: NEVER [budget-refusal-is-explicit] a call a Moot's budget stops is dropped, waited out, retried, placed elsewhere or reported as another cause, because the refusal is a plain answer to the asker naming the dimension, the figures and the reset time
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: arch_read_production_code over the placement resource, the remote call planner and the failure cause enum, judged by awk and grep.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init budget-refusal-is-explicit "${1:-}"

resource_path='placement-service/src/main/java/ai/kubemoot/placement/PlacementResource.java'
planner_path='agent-runtime/src/main/java/ai/kubemoot/agent/modelserver/RemoteCallPlanner.java'

# file_text <evidence> <path>: the lines of one file, without the evidence prefix.
file_text() {
  grep -F "./${2}:" <<<"${1}" | sed -E 's/^[^:]+:[0-9]+://' || true
}

# method_body <text> <signature regex>: the method from its signature line to its closing brace at four spaces.
method_body() {
  SIG="$2" awk '$0 ~ ENVIRON["SIG"] { on = 1 } on { print } on && /^    }/ { exit }' <<<"$1"
}

code=""
if ! code="$(arch_read_production_code)"; then code=""; fi
resource="$(file_text "${code}" "${resource_path}")"
planner="$(file_text "${code}" "${planner_path}")"

# ticket-before-check: PlacementResource.place asks the budget before it calls engine.place.
place="$(method_body "${resource}" 'Response place\(')"
check_at="$(grep -nE 'budgetRefusal\(|budget\.check\(' <<<"${place}" | head -n 1 | cut -d: -f1)"
engine_at="$(grep -nE 'engine\.place\(' <<<"${place}" | head -n 1 | cut -d: -f1)"
if [ -z "${place}" ]; then
  arch_fail ticket-before-check "the place function is not in ${resource_path}, so the order cannot be checked"
elif [ -z "${check_at}" ] || { [ -n "${engine_at}" ] && [ "${engine_at}" -lt "${check_at}" ]; }; then
  arch_fail ticket-before-check "place in ${resource_path} calls engine.place before it asks the budget (budgetRefusal), so a refused call claims a ticket"
fi

# refusal-without-figures: budgetRefusalBody carries the code budget_exhausted and the dimension, used, limit and reset time.
refusal="$(method_body "${resource}" 'ObjectNode budgetRefusal(Body)?\(')"
if [ -z "${refusal}" ]; then
  arch_fail refusal-without-figures "budgetRefusalBody is not in ${resource_path}, so the refusal cannot be checked"
else
  grep -qE 'BUDGET_EXHAUSTED|budget_exhausted' <<<"${refusal}" ||
    arch_fail refusal-without-figures "budgetRefusalBody in ${resource_path} leaves out the code budget_exhausted"
  for field in DIMENSION USED LIMIT RESETS_AT; do
    grep -qE "WireFields\.${field}([^A-Za-z_]|\$)" <<<"${refusal}" ||
      arch_fail refusal-without-figures "budgetRefusalBody in ${resource_path} leaves out ${field}"
  done
fi

# client-waits-or-retries: RemoteCallPlanner.place throws BudgetExhaustedException for a 409 whose code is budget_exhausted.
planned="$(method_body "${planner}" 'Optional<CallPlanner\.Placement> place\(')"
if [ -z "${planned}" ]; then
  arch_fail client-waits-or-retries "the place function is not in ${planner_path}, so the refusal cannot be checked"
elif ! grep -qE '409' <<<"${planned}" || ! grep -qE 'BUDGET_EXHAUSTED|budget_exhausted' <<<"${planned}" ||
  ! grep -qE 'throw new BudgetExhaustedException\(' <<<"${planned}"; then
  arch_fail client-waits-or-retries "place in ${planner_path} does not throw BudgetExhaustedException for a 409 whose code is budget_exhausted"
fi

# no-failure-cause: the FailureCause enum has a BUDGET_EXHAUSTED entry.
cause_file="$(grep -E ':[[:space:]]*(public |private )?enum FailureCause\b' <<<"${code}" | head -n 1 | sed -E 's/^\.\/([^:]+):.*/\1/')"
if [ -z "${cause_file}" ]; then
  arch_fail no-failure-cause "the FailureCause enum is not in the tree, so its entries cannot be checked"
elif [ -z "$(file_text "${code}" "${cause_file}" | grep -E '^[[:space:]]*BUDGET_EXHAUSTED[[:space:]]*[(,;]' || true)" ]; then
  arch_fail no-failure-cause "the FailureCause enum in ${cause_file} has no BUDGET_EXHAUSTED entry"
fi
arch_done
