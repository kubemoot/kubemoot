#!/usr/bin/env bash
# Rule: concern-wakes-only-with-claim
# ADL: ASSERT [concern-wakes-only-with-claim] a concern re-convenes or rechecks another agent only when its structured fields name the claim of the finding it doubts (signalDoubted) and what contradicts it (signalContradiction); a concern without both is recorded as the reviewer's note, reaches the synthesis and wakes nobody, and a failed agent still counts as a failure
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: awk over the bodies of the named Java methods, read through arch_read_production_code and judged with grep.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init concern-wakes-only-with-claim "${1:-}"
verdicts=agent-runtime/src/main/java/ai/kubemoot/agent/nats/SignalVerdicts.java
orch=agent-runtime/src/main/java/ai/kubemoot/agent/nats/DiscussionOrchestrator.java
code=""
BODY=""
if ! code="$(arch_read_production_code)"; then code=""; fi

# file_lines <path>: the non-comment lines of one production file, without the path and line prefix.
file_lines() { awk -v p="./$1:" 'index($0, p) == 1' <<<"${code}" | sed -E 's/^[^:]*:[0-9]+://'; }

# body_of <path> <method>: every method of that name, from its signature to the closing brace at four spaces.
body_of() {
  file_lines "$1" | awk -v re="^    [^ ].*[[:space:]]$2[(]" '$0 ~ re { on = 1 } on { print } on && /^    }$/ { on = 0 }'
}

# need <case> <path> <method>: sets BODY, or fails the case naming what is missing and returns 1.
need() {
  BODY="$(body_of "$2" "$3")"
  [ -n "${BODY}" ] && return 0
  if [ -z "$(file_lines "$2")" ]; then
    arch_fail "$1" "$2 is missing, so $3 cannot be checked"
  else
    arch_fail "$1" "$2 has no method $3, so nothing can be checked"
  fi
  return 1
}

# called_bodies <path> <body>: the bodies of the methods of the same file that <body> calls by their plain name.
called_bodies() {
  local name out=""
  while IFS= read -r name; do
    [ -n "${name}" ] && out+="$(body_of "$1" "${name}")"$'\n'
  done < <(grep -oE '(^|[^.A-Za-z0-9_])[a-z][A-Za-z0-9_]*\(' <<<"$2" | sed -E 's/^[^a-z]*//; s/\($//' | sort -u)
  printf '%s' "${out}"
}

# concern-wakes-only-with-claim/reads-the-text
# The code that decides: the overloads of SignalVerdicts.of and namesDoubt, and the orchestrator's namedDomains and the helpers it uses.
text_test='\.(contains|matches|startsWith|endsWith|indexOf|equalsIgnoreCase|toLowerCase|toUpperCase|split)\(|Pattern|regex|replaceAll'
text_source='stated\(\)|statement|content|\.text\b|text\(\)'
decide=""
for m in of namesDoubt; do
  BODY="$(body_of "${verdicts}" "${m}")"
  decide+="${BODY}"$'\n'
done
if need reads-the-text "${orch}" namedDomains; then
  decide+="${BODY}"$'\n'"$(called_bodies "${orch}" "${BODY}")"$'\n'
fi
if [ -z "${decide//[[:space:]]/}" ]; then
  arch_fail reads-the-text "no method that decides whether a concern wakes an agent was found, so nothing can be checked"
else
  hits="$(grep -E "${text_source}" <<<"${decide}" | grep -E "${text_test}" || true)"
  while IFS= read -r line; do
    [ -n "${line}" ] && arch_fail reads-the-text "the code that decides whether a concern wakes an agent tests the concern's text: $(sed -E 's/^[[:space:]]+//' <<<"${line}")"
  done <<<"${hits}"
fi

# concern-wakes-only-with-claim/recheck-ungated
if need recheck-ungated "${verdicts}" of; then
  grep -qE 'namesDoubt\(' <<<"${BODY}" || arch_fail recheck-ungated "${verdicts}: SignalVerdicts.of publishes a concern that names an agent as the recheck question without testing namesDoubt"
fi

# concern-wakes-only-with-claim/reengage-ungated
# The test may sit in a helper of the same file that namedDomains calls (wakesNobody).
if need reengage-ungated "${orch}" namedDomains; then
  reach="${BODY}"$'\n'"$(called_bodies "${orch}" "${BODY}")"
  grep -qE 'namesDoubt\(' <<<"${reach}" || arch_fail reengage-ungated "${orch}: namedDomains returns the domains of a concern without testing namesDoubt, so each domain owner is re-convened"
fi

# concern-wakes-only-with-claim/question-needs-no-claim: an allowance. A plain question starts its recheck without a claim, so nothing is judged here.

# concern-wakes-only-with-claim/claim-field-dropped
if need claim-field-dropped "${verdicts}" verdict; then
  grep -qE 'FIELD_DOUBTED' <<<"${BODY}" || arch_fail claim-field-dropped "${verdicts}: SignalVerdicts.verdict does not put the claim in the verdict's metadata (FIELD_DOUBTED)"
fi
arch_done
