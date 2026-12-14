#!/usr/bin/env bash
# Rule: ephemeral-retires-after-writeup
# ADL: ASSERT [ephemeral-retires-after-writeup] an ephemeral crew is retired only after the operator asked it to write up (the retirement is recorded first) and the request answered, closed or passed its safety window, with the ledger entry written first, and it is retired by deleting the Crew alone, never its agents, Deployments or namespace, so the Crew finalizer still promotes its facts to the Moot
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: arch_read_production_code (comments already dropped), judged by awk and grep over the bodies of the lifecycle functions.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init ephemeral-retires-after-writeup "${1:-}"

lifecycle_path='operator/internal/controller/crew_lifecycle.go'
controller_path='operator/internal/controller/crew_controller.go'

# file_text <path>: the lines of one production file, without the evidence prefix.
file_text() {
  grep -F "./${2}:" <<<"${1}" | sed -E 's/^[^:]+:[0-9]+://' || true
}

# func_body <text> <name>: the function from its func line (a method or not) to its closing brace at column 0.
func_body() {
  awk -v name="$2" '$0 ~ "^func (\\([^)]*\\) )?" name "\\(" { on = 1 } on { print } on && /^}/ { exit }' <<<"$1"
}

# need_body <text> <name> <case>: print the body, or fail the case and return 1 when the function is missing.
need_body() {
  local body
  body="$(func_body "$1" "$2")"
  if [ -z "${body}" ]; then
    arch_fail "$3" "the function $2 is not in the file, so the case cannot be checked"
    return 1
  fi
  printf '%s\n' "${body}"
}

code=""
if ! code="$(arch_read_production_code)"; then code=""; fi
lifecycle="$(file_text "${code}" "${lifecycle_path}")"
controller="$(file_text "${code}" "${controller_path}")"

# helper_vars <body>: the variables the body takes from a helper that reads thread state (busy, open, thread in its name).
helper_vars() {
  grep -iE ':=[[:space:]]*[A-Za-z_.]*(busy|open|thread)[A-Za-z]*\(' <<<"$1" | sed -E 's/^[[:space:]]*([A-Za-z_]+)[[:space:]]*:=.*/\1/' || true
}

# waits_before_ask <body> <state regex>: exit 0 when a stepWait return, inside a test of the state, comes before the first stepAsk return.
waits_before_ask() {
  awk -v re="$2" '
    /step: *stepAsk/ { exit !ok }
    /^\t}/ { armed = 0 }
    $0 ~ re && /^[[:space:]]*(if|case)[[:space:]]/ { armed = 1 }
    armed && /step: *stepWait/ { ok = 1 }
    END { exit !ok }
  ' <<<"$1"
}

# nothing-read: the tree holds no crew lifecycle file or no crew controller; no other case is judged.
if [ -z "${lifecycle}" ] || [ -z "${controller}" ]; then
  arch_fail nothing-read "the tree holds no ${lifecycle_path} or no ${controller_path}, so nothing was checked"
  arch_done
  exit 0
fi

# end-without-request: decideLifecycle must not name stepEnd; only decideRetirement may end a retirement.
if decide="$(need_body "${lifecycle}" decideLifecycle end-without-request)"; then
  if grep -q 'stepEnd' <<<"${decide}"; then
    arch_fail end-without-request "decideLifecycle in ${lifecycle_path} can return stepEnd, so a crew whose write-up was never requested is retired"
  fi
fi

# end-without-answer: decideRetirement reads the answer, the close of the thread and the safety window from RequestedAt.
if retire="$(need_body "${lifecycle}" decideRetirement end-without-answer)"; then
  for part in WrittenUpAt ClosedAt safetyWindow RequestedAt; do
    grep -q "${part}" <<<"${retire}" ||
      arch_fail end-without-answer "decideRetirement in ${lifecycle_path} no longer reads ${part}"
  done
fi

# idle-ignores-open-threads: a stepWait return that depends on the open-thread state comes before the stepAsk return.
if [ -n "${decide:-}" ]; then
  state='OpenThreads|OpenThreadsOverflow'
  for v in $(helper_vars "${decide}"); do state="${state}|(^|[^A-Za-z_])${v}([^A-Za-z_]|$)"; done
  if grep -q 'step: *stepAsk' <<<"${decide}" && ! waits_before_ask "${decide}" "${state}"; then
    arch_fail idle-ignores-open-threads "decideLifecycle in ${lifecycle_path} can return stepAsk without first returning stepWait on the open-thread state"
  fi
fi

# ledger-after-delete: endRetirement calls appendLedger before it deletes the Crew.
if ending="$(need_body "${lifecycle}" endRetirement ledger-after-delete)"; then
  ledger_at="$(grep -n 'appendLedger(' <<<"${ending}" | head -n 1 | cut -d: -f1)"
  delete_at="$(grep -nE '\.Delete\(' <<<"${ending}" | head -n 1 | cut -d: -f1)"
  if [ -n "${delete_at}" ] && { [ -z "${ledger_at}" ] || [ "${delete_at}" -lt "${ledger_at}" ]; }; then
    arch_fail ledger-after-delete "endRetirement in ${lifecycle_path} deletes the Crew before it calls appendLedger"
  fi
fi

# retires-by-parts: the lifecycle file deletes only the Crew itself.
parts="$(grep -E 'DeleteAllOf\(|deleteCrewAgents|removeCrewAssets|reconcileNamespaceCrews' <<<"${lifecycle}" || true)"
others="$(grep -E '\.Delete\(' <<<"${lifecycle}" | grep -vE '\.Delete\([a-z]+, *&?crew\)' || true)"
for hit in ${parts:+"${parts}"} ${others:+"${others}"}; do
  arch_fail retires-by-parts "${lifecycle_path} deletes more than the Crew: ${hit}"
done

# standing-reaches-lifecycle: reconcileLifecycle tests IsEphemeral before it calls decideLifecycle.
if recon="$(need_body "${lifecycle}" reconcileLifecycle standing-reaches-lifecycle)"; then
  call_at="$(grep -n 'decideLifecycle(' <<<"${recon}" | head -n 1 | cut -d: -f1)"
  test_at="$(grep -n 'IsEphemeral' <<<"${recon}" | head -n 1 | cut -d: -f1)"
  if [ -n "${call_at}" ] && { [ -z "${test_at}" ] || [ "${test_at}" -gt "${call_at}" ]; }; then
    arch_fail standing-reaches-lifecycle "reconcileLifecycle in ${lifecycle_path} calls decideLifecycle without testing IsEphemeral first"
  fi
fi

# lifecycle-not-reconciled: Reconcile of the crew controller calls withLifecycle.
if reconcile="$(need_body "${controller}" Reconcile lifecycle-not-reconciled)"; then
  grep -q 'withLifecycle(' <<<"${reconcile}" ||
    arch_fail lifecycle-not-reconciled "Reconcile in ${controller_path} never calls withLifecycle"
fi
arch_done
