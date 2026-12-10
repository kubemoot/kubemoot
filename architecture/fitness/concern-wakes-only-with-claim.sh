#!/usr/bin/env bash
# Rule: concern-wakes-only-with-claim
# ADL: ASSERT [concern-wakes-only-with-claim] a concern re-convenes or rechecks another agent only when its structured fields name a claim of the finding (signalClaim) and the evidence that contradicts it (signalEvidence); a concern without both is recorded as the reviewer's note, reaches the synthesis and wakes nobody, and a failed agent still counts as a failure
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: awk over the bodies of the named Java methods, read through arch_read_production_code and judged with grep.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init concern-wakes-only-with-claim "${1:-}"
nats=agent-runtime/src/main/java/ai/kubemoot/agent/nats
verdicts="${nats}/SignalVerdicts.java"
orch="${nats}/DiscussionOrchestrator.java"
call=agent-runtime/src/main/java/ai/kubemoot/agent/signal/SignalCall.java
code=""
BODY=""
if ! code="$(arch_read_production_code)"; then code=""; fi

# file_lines <path>: the non-comment lines of one production file, without the path and line prefix.
file_lines() { awk -v p="./$1:" 'index($0, p) == 1' <<<"${code}" | sed -E 's/^[^:]*:[0-9]+://'; }

# body_of <path> <method>: every method of that name at class level, from its signature to the closing brace at four spaces.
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

# tests_claim <path> <method>: true when the method body, or the body of a method of the same file it calls, tests namesClaim.
tests_claim() {
  local callee
  grep -qE 'namesClaim\(' <<<"${BODY}" && return 0
  for callee in $(grep -oE '[a-zA-Z]+\(' <<<"${BODY}" | tr -d '(' | sort -u); do
    body_of "$1" "${callee}" | grep -qE 'namesClaim\(' && return 0
  done
  return 1
}

# concern-wakes-only-with-claim/reads-the-text
# The methods that decide whether a concern wakes an agent must not test the concern's statement or content.
text_source='statement|content|stated\(|FIELD_STATEMENT'
text_test='\.(contains|matches|startsWith|endsWith|indexOf|replaceAll|regionMatches|find)\(|Pattern|Matcher|containsAny'
check_reads_text() {
  local path="$1" method="$2"
  [ -f "${path}" ] || return 0
  BODY="$(body_of "${path}" "${method}")"
  if grep -qiE "${text_source}" <<<"${BODY}" && grep -qE "${text_test}" <<<"${BODY}"; then
    arch_fail reads-the-text "${path}: ${method} tests the text of the concern: $(grep -iE "${text_test}" <<<"${BODY}" | head -n 1 | sed 's/^[[:space:]]*//')"
  fi
}
check_reads_text "${verdicts}" of
for m in namedDomains wakesNobody isConcern namesClaim raisesDoubt; do check_reads_text "${orch}" "${m}"; done
check_reads_text "${call}" namesClaim

# concern-wakes-only-with-claim/recheck-ungated
if need recheck-ungated "${verdicts}" of; then
  grep -qE 'namesClaim\(' <<<"${BODY}" || arch_fail recheck-ungated "${verdicts}: of publishes a concern that names an agent as the recheck question without testing namesClaim"
fi

# concern-wakes-only-with-claim/reengage-ungated
# concern-wakes-only-with-claim/question-needs-no-claim: allowed, so nothing here asks a plain question for a claim; only the concern's path is tested.
if need reengage-ungated "${orch}" namedDomains; then
  tests_claim "${orch}" || arch_fail reengage-ungated "${orch}: namedDomains returns the domains of a concern without testing namesClaim"
fi

# concern-wakes-only-with-claim/claim-field-dropped
if need claim-field-dropped "${verdicts}" verdict; then
  grep -E 'FIELD_CLAIM' <<<"${BODY}" | grep -qiE 'put' || arch_fail claim-field-dropped "${verdicts}: verdict does not put the claim (FIELD_CLAIM) in the verdict's metadata"
fi
arch_done
