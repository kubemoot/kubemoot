#!/usr/bin/env bash
# Rule: recruitment-state-not-timers
# ADL: NEVER [recruitment-state-not-timers] the recruitment code decides when a request moves by the clock: it moves on a state it observes (a watch event, a status change, a thread settling), and a timeout is only a safety net
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: arch_read_production_code over the Recruitment controller files and the recruit intake, judged by grep.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init recruitment-state-not-timers "${1:-}"

code=""
if ! code="$(arch_read_production_code)"; then code=""; fi

# recruit_lines: the production lines of the Recruitment controller files and of the recruit intake package.
recruit_lines() {
  grep -E '^\./operator/internal/(controller/recruitment[a-z_]*\.go|recruitintake/[a-z_]*\.go):' <<<"${code}" || true
}
lines="$(recruit_lines)"

# recruitment-state-not-timers/nothing-read: with no Recruitment controller file in the tree nothing was checked, and the other cases are not judged.
if [ -z "$(grep -E '^\./operator/internal/controller/recruitment_controller\.go:' <<<"${lines}" || true)" ]; then
  arch_fail nothing-read "the tree holds no operator/internal/controller/recruitment_controller.go, so nothing can be checked"
  arch_done
  exit $?
fi

# report_matches <case> <pattern> <what>: one failure per line of the recruit files that matches the pattern.
report_matches() {
  local hit
  while IFS= read -r hit; do
    [ -n "${hit}" ] || continue
    arch_fail "$1" "${hit%%:*} line $(cut -d: -f2 <<<"${hit}") $3"
  done < <(grep -iE "$2" <<<"${lines}" | sed -E 's/^(\.\/[^:]+:[0-9]+):.*/\1/' || true)
}

# recruitment-state-not-timers/requeues-after-a-delay: no RequeueAfter, and no helper named for a requeue in time.
report_matches requeues-after-a-delay 'RequeueAfter|requeueNow|requeueLater|requeueIn' "asks for a later reconcile; the request moves on a watch event or a status change"

# recruitment-state-not-timers/waits-on-a-clock (and the allowance tests-may-wait: the reader holds no test file): no sleep, timer, ticker or time.After.
report_matches waits-on-a-clock 'time\.(Sleep|After|AfterFunc|NewTimer|NewTicker|Tick)\(' "waits on a clock; the request moves on a state it observes"
arch_done
