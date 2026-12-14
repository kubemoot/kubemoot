#!/usr/bin/env bash
# Rule: budget-refusal-is-explicit
# ADL: NEVER [budget-refusal-is-explicit] a call a Moot's budget stops is dropped, waited out, retried, placed elsewhere or reported as another cause, because the refusal is a plain answer to the asker naming the dimension, the figures and the reset time
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: arch_read_production_code over PlacementResource, RemoteCallPlanner and FailureCause, with method bodies cut out by awk and judged by awk and grep.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init budget-refusal-is-explicit "${1:-}"

resource_path='placement-service/src/main/java/ai/kubemoot/placement/PlacementResource.java'
planner_path='agent-runtime/src/main/java/ai/kubemoot/agent/modelserver/RemoteCallPlanner.java'
cause_path='agent-runtime/src/main/java/ai/kubemoot/agent/nats/FailureCause.java'

code=""
if ! code="$(arch_read_production_code)"; then code=""; fi

# file_text <path>: the production lines of one file with the path and line number cut off.
file_text() { grep -F "./$1:" <<<"${code}" | sed -E 's/^[^:]+:[0-9]+://' || true; }

# method_body <start-regex>: the lines of the method whose first line matches, up to its closing brace at four spaces.
method_body() { AWK_RE="$1" awk '$0 ~ ENVIRON["AWK_RE"] { on = 1 } on { print } on && /^    }$/ { exit }'; }

resource="$(file_text "${resource_path}")"
planner="$(file_text "${planner_path}")"
cause="$(file_text "${cause_path}")"

# line_of <regex> <text>: the number of the first line of text that matches, or nothing.
line_of() { AWK_RE="$1" awk '$0 ~ ENVIRON["AWK_RE"] { print NR; exit }' <<<"$2"; }

# ticket-before-check: place of PlacementResource asks the budget before it calls engine.place.
if [ -z "${resource}" ]; then
  arch_fail ticket-before-check "${resource_path} is not in the tree, so the place function cannot be checked"
else
  place="$(method_body '^    public Response place\(' <<<"${resource}")"
  asked="$(line_of 'budgetRefusal\(|budget\.check\(' "${place}")"
  placed="$(line_of 'engine\.place\(' "${place}")"
  if [ -z "${place}" ]; then
    arch_fail ticket-before-check "the place function is not in ${resource_path}"
  elif [ -n "${placed}" ] && { [ -z "${asked}" ] || [ "${placed}" -lt "${asked}" ]; }; then
    arch_fail ticket-before-check "place in ${resource_path} calls engine.place before it asks the budget, so a refused call claims a ticket"
  fi
fi

# refusal_body: the method of PlacementResource that builds the body of the budget refusal (it names budget_exhausted and builds an object).
refusal_body() {
  awk '
    /^    [^ \/*@}].*\) (throws [A-Za-z, ]+ )?\{$/ { block = ""; on = 1 }
    on { block = block $0 "\n" }
    on && /^    }$/ { on = 0; if (block ~ /createObjectNode\(/ && block ~ /BUDGET_EXHAUSTED|budget_exhausted/) { printf "%s", block } }
  ' <<<"${resource}"
}

# refusal-without-figures: that body holds the code, the dimension, the figure used, the limit and the reset time.
if [ -z "${resource}" ]; then
  arch_fail refusal-without-figures "${resource_path} is not in the tree, so the refusal cannot be checked"
else
  refusal="$(refusal_body)"
  if [ -z "${refusal}" ]; then
    arch_fail refusal-without-figures "${resource_path} builds no refusal body that names budget_exhausted"
  else
    grep -qE '"code"|\.CODE' <<<"${refusal}" || arch_fail refusal-without-figures "the budget refusal in ${resource_path} has no code"
    for field in DIMENSION USED LIMIT RESETS_AT; do
      grep -qE "put\\(.*${field}" <<<"${refusal}" || arch_fail refusal-without-figures "the budget refusal in ${resource_path} leaves out ${field}"
    done
  fi
fi

# client-waits-or-retries: place of RemoteCallPlanner throws BudgetExhaustedException for a 409 whose code is budget_exhausted,
# before any other answer to a 409 that returns no room.
if [ -z "${planner}" ]; then
  arch_fail client-waits-or-retries "${planner_path} is not in the tree, so the place function cannot be checked"
else
  place="$(method_body '^    public Optional<CallPlanner\.Placement> place\(' <<<"${planner}")"
  thrown="$(line_of 'throw new BudgetExhaustedException' "${place}")"
  coded="$(line_of 'BUDGET_EXHAUSTED|budget_exhausted' "${place}")"
  empty="$(line_of 'return Optional\.empty\(\)' "${place}")"
  if [ -z "${place}" ]; then
    arch_fail client-waits-or-retries "the place function is not in ${planner_path}"
  elif [ -z "${thrown}" ] || [ -z "${coded}" ] || [ "${coded}" -gt "${thrown}" ]; then
    arch_fail client-waits-or-retries "place in ${planner_path} does not throw BudgetExhaustedException for a 409 whose code is budget_exhausted"
  elif [ -n "${empty}" ] && [ "${empty}" -lt "${thrown}" ]; then
    arch_fail client-waits-or-retries "place in ${planner_path} answers a 409 with no room before it reads the budget_exhausted code"
  fi
fi

# no-failure-cause: the FailureCause enum has a BUDGET_EXHAUSTED entry.
if [ -z "${cause}" ]; then
  arch_fail no-failure-cause "${cause_path} is not in the tree, so the failure causes cannot be checked"
elif [ "$(grep -cE '^[[:space:]]*BUDGET_EXHAUSTED[[:space:]]*\(' <<<"${cause}")" -eq 0 ]; then
  arch_fail no-failure-cause "the FailureCause enum in ${cause_path} has no BUDGET_EXHAUSTED entry, so a refused agent is reported as another cause"
fi
arch_done
