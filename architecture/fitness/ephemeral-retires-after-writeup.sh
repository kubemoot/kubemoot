#!/usr/bin/env bash
# Rule: ephemeral-retires-after-writeup
# ADL: ASSERT [ephemeral-retires-after-writeup] an ephemeral crew is retired only after the operator asked it to write up (the retirement is recorded first) and the request answered, closed or passed its safety window, with the ledger entry written first, and it is retired by deleting the Crew alone, never its agents, Deployments or namespace, so the Crew finalizer still promotes its facts to the Moot
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: awk over the bodies of the named Go functions of the crew lifecycle and crew controller files, read through arch_read_production_code and judged with grep; a tree missing either file fails nothing-read alone.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init ephemeral-retires-after-writeup "${1:-}"
lifecycle=operator/internal/controller/crew_lifecycle.go
controller=operator/internal/controller/crew_controller.go
code=""
BODY=""
if ! code="$(arch_read_production_code)"; then code=""; fi

# file_lines <path>: the non-comment lines of one production file, without the path and line prefix.
file_lines() { awk -v p="./$1:" 'index($0, p) == 1' <<<"${code}" | sed -E 's/^[^:]*:[0-9]+://'; }

# body_of <path> <func>: the function or method of that name, from its signature to the closing brace at column 0.
body_of() {
  file_lines "$1" | awk -v n="$2" '$0 ~ ("^func ([(][^)]*[)] )?" n "[(]") { on = 1 } on { print } on && /^}/ { on = 0 }'
}

# need <case> <path> <func>: sets BODY, or fails the case naming what is missing and returns 1.
need() {
  BODY="$(body_of "$2" "$3")"
  [ -n "${BODY}" ] && return 0
  arch_fail "$1" "$2 has no function $3, so nothing can be checked"
  return 1
}

# line_of <text> <body>: the number of the first line of the body that holds the text, empty when none does.
line_of() { awk -v p="$1" 'index($0, p) { print NR; exit }' <<<"$2"; }

# before <text> <text> <body>: succeeds when the first text is on an earlier line of the body than the second, and both are there.
before() {
  local a b
  a="$(line_of "$1" "$3")"
  b="$(line_of "$2" "$3")"
  [ -n "${a}" ] && [ -n "${b}" ] && [ "${a}" -lt "${b}" ]
}

# end-without-request
check_end_without_request() {
  need end-without-request "${lifecycle}" decideLifecycle || return 0
  ! grep -qF 'stepEnd' <<<"${BODY}" ||
    arch_fail end-without-request "decideLifecycle in ${lifecycle} can return stepEnd, so a crew nobody asked to write up is retired"
}

# end-without-answer
check_end_without_answer() {
  local part
  need end-without-answer "${lifecycle}" decideRetirement || return 0
  for part in 'WrittenUpAt' 'ClosedAt' 'RequestedAt\.Add\(s\.safetyWindow'; do
    grep -qE "${part}" <<<"${BODY}" ||
      arch_fail end-without-answer "decideRetirement in ${lifecycle} no longer reads ${part//\\/}"
  done
}

# idle-ignores-open-threads: decideLifecycle waits on busy.live before it asks, and busyState reads both the open threads and their overflow.
check_idle_reads_open_threads() {
  need idle-ignores-open-threads "${lifecycle}" decideLifecycle || return 0
  before 'busy.live' 'stepAsk' "${BODY}" ||
    arch_fail idle-ignores-open-threads "decideLifecycle in ${lifecycle} returns stepAsk without waiting on busy.live first"
  need idle-ignores-open-threads "${lifecycle}" busyState || return 0
  grep -qF 'Status.OpenThreads {' <<<"${BODY}" && grep -qF 'OpenThreadsOverflow' <<<"${BODY}" ||
    arch_fail idle-ignores-open-threads "busyState in ${lifecycle} does not read both the open threads and their overflow"
}

# ledger-after-delete
check_ledger_first() {
  need ledger-after-delete "${lifecycle}" endRetirement || return 0
  before 'appendLedger(' 'r.Delete(ctx, crew)' "${BODY}" ||
    arch_fail ledger-after-delete "endRetirement in ${lifecycle} does not call appendLedger before it deletes the Crew"
}

# retires-by-parts: the only delete in the file is of the Crew itself, and the cascade functions are never called.
check_deletes_only_the_crew() {
  local lines others
  lines="$(file_lines "${lifecycle}")"
  others="$(grep -E '\.Delete[A-Za-z]*\(' <<<"${lines}" | grep -vF 'r.Delete(ctx, crew)' || true)"
  [ -z "${others}" ] ||
    arch_fail retires-by-parts "${lifecycle} deletes something other than the Crew: $(head -n 1 <<<"${others}")"
  ! grep -qE '(deleteCrewAgents|removeCrewAssets|reconcileNamespaceCrews|removeNamespaceCrew)\(' <<<"${lines}" ||
    arch_fail retires-by-parts "${lifecycle} calls a function of the Crew finalizer by hand"
}

# standing-reaches-lifecycle
check_standing_is_skipped() {
  need standing-reaches-lifecycle "${lifecycle}" reconcileLifecycle || return 0
  before 'IsEphemeral' 'decideLifecycle(' "${BODY}" ||
    arch_fail standing-reaches-lifecycle "reconcileLifecycle in ${lifecycle} does not test IsEphemeral before decideLifecycle"
}

# lifecycle-not-reconciled
check_lifecycle_is_called() {
  need lifecycle-not-reconciled "${controller}" Reconcile || return 0
  grep -qF 'withLifecycle(' <<<"${BODY}" ||
    arch_fail lifecycle-not-reconciled "Reconcile in ${controller} never calls withLifecycle"
}

# nothing-read: with no lifecycle file or no crew controller nothing is checked, and no other case is judged.
if [ -z "$(file_lines "${lifecycle}")" ] || [ -z "$(file_lines "${controller}")" ]; then
  arch_fail nothing-read "${lifecycle} or ${controller} is missing, so nothing says how an ephemeral crew retires"
else
  check_end_without_request
  check_end_without_answer
  check_idle_reads_open_threads
  check_ledger_first
  check_deletes_only_the_crew
  check_standing_is_skipped
  check_lifecycle_is_called
fi
arch_done
