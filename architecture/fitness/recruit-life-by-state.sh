#!/usr/bin/env bash
# Rule: recruit-life-by-state
# ADL: NEVER [recruit-life-by-state] a recruit or a recruited crew is put to sleep, retired or promoted by a duration or a count: it follows an open thread, a person's annotation or a need for a slot
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: arch_read_production_code over the file of the recruit's life, judged by grep.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init recruit-life-by-state "${1:-}"

code=""
if ! code="$(arch_read_production_code)"; then code=""; fi

life_path='operator/internal/controller/recruitment_life.go'
life="$(grep -F "./${life_path}:" <<<"${code}" || true)"

# recruit-life-by-state/nothing-read: with no file of the recruit's life in the tree nothing was checked, and the other cases are not judged.
if [ -z "${life}" ]; then
  arch_fail nothing-read "the tree holds no ${life_path}, so nothing can be checked"
  arch_done
  exit $?
fi

# report_matches <case> <pattern> <what>: one failure per line of the file that matches the pattern.
report_matches() {
  local hit
  while IFS= read -r hit; do
    [ -n "${hit}" ] || continue
    arch_fail "$1" "${life_path} line $(cut -d: -f2 <<<"${hit}") $3"
  done < <(grep -E "$2" <<<"${life}" || true)
}

# recruit-life-by-state/sleeps-on-an-idle-duration: time passing, a Duration or an identifier named for idle.
report_matches sleeps-on-an-idle-duration 'time\.(Since|Until|Now)\(|\.Sub\(|Duration|[iI]dle(For|After|Timeout|Window|Duration|Seconds|Minutes)' "measures time passing; a recruit sleeps when its crew has no open thread"

# recruit-life-by-state/promotes-on-a-count: a promotion threshold, count, promote-after value or number of uses.
report_matches promotes-on-a-count '[pP]romot[A-Za-z]*(After|Threshold|Count|Uses|Min)|(Threshold|Uses|UseCount)[A-Za-z]*[pP]romot' "names a promotion threshold or count; only a person promotes a recruit"
arch_done
