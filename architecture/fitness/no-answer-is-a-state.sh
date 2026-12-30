#!/usr/bin/env bash
# Rule: no-answer-is-a-state
# ADL: ASSERT [no-answer-is-a-state] a published answer never consists only of table-protocol lines, which are bracket tags named with a word of the table itself and lines that are nothing but one bracket tag of uppercase words followed by key=value pairs: a synthesis result that is empty or holds only such lines, a discussion whose contributions all lack findings, and a failed or overrun synthesis with nothing found, close as not answered with a message that says what could not be answered and a way around it, or with the reason when the signals name a capacity or infrastructure one, without a second synthesis call, and a fitness trial that closed so passes no gate
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: awk extracts the Java and Go methods of the PATHS files and the test sources; grep judges their text.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init no-answer-is-a-state "${1:-}"

nats=agent-runtime/src/main/java/ai/kubemoot/agent/nats
orch="${nats}/DiscussionOrchestrator.java"
wire="${nats}/CoordinatorWire.java"
facts="${nats}/DiscussionFacts.java"
eval_go=operator/pkg/fitnessscript/evaluate.go
text=agent-runtime/src/main/java/ai/kubemoot/agent/chat/ProtocolText.java
paths=("${text}" "${orch}" "${wire}" "${facts}" "${eval_go}")

# code <file>: the file without comments.
code() { sed -E 's#^[[:space:]]*(//|/\*|\*).*##; s#[[:space:]]//[^"]*$##' "$1"; }
# flat: stdin as one line with single spaces.
flat() { tr '\n' ' ' | tr -s '[:space:]' ' '; }
# java <file> <method>: the lines of a method declared at the class's first level.
java() { code "$1" | awk -v s="^    ([A-Za-z].*[ .>])?$2\\\\(" '$0 ~ s {p=1} p {print} p && /^    }$/ {exit}'; }
# gofn <name>: the lines of a top-level function of evaluate.go.
gofn() { code "${eval_go}" | awk -v s="^func $1\\\\(" '$0 ~ s {p=1} p {print} p && /^}/ {exit}'; }
# block <regex>: from stdin, the first line matching regex through the brace that closes it.
block() {
  RE="$1" awk '!p && $0 ~ ENVIRON["RE"] {p=1} p {print; o=gsub(/\{/, "{"); c=gsub(/\}/, "}"); d+=o-c; if (d <= 0) exit}'
}
# has <text> <regex>: the text holds a match.
has() { grep -qE -- "$2" <<<"$1"; }
# count <text> <regex>: the number of matches.
count() { grep -oE -- "$2" <<<"$1" | wc -l; }
# need <case> <text> <regex> <message>: fails the case when the text holds no match.
need() { has "$2" "$3" || arch_fail "$1" "$4"; }
# every <case> <statements> <regex> <message>: there is a statement, and each one holds a match.
every() {
  local line
  [ -n "$2" ] || { arch_fail "$1" "$4"; return; }
  while IFS= read -r line; do need "$1" "${line}" "$3" "$4"; done <<<"$2"
}
# closes <text>: each closeThread statement of the text on its own line.
closes() { grep -oE 'closeThread\([^;]*;' <<<"$1"; }

# Case published-unchecked: every model text goes through publishable, which asks isNoAnswer.
published_unchecked() {
  local m body
  for m in runSynthesis completeDirectAnswer reviseDraft; do
    body="$(java "${orch}" "${m}" | flat)"
    need published-unchecked "${body}" '= publishable\(' "${orch}: ${m} does not take its text from publishable"
  done
  need published-unchecked "$(java "${orch}" publishable | flat)" 'ProtocolText\.isNoAnswer\(' \
    "${orch}: publishable does not ask ProtocolText.isNoAnswer"
}

# Case words-only: a line of a bracket tag with key=value pairs is a protocol line, whatever its words are.
words_only() {
  need words-only "$(java "${text}" endOfProtocolLine | flat)" 'endOfPairsTag\(' \
    "${text}: endOfProtocolLine does not call endOfPairsTag"
}

# Case pairs-check-conditional: the pairs form is returned when endOfTag found no tag, under no other condition.
# With no call at all the case is words-only.
pairs_conditional() {
  local body declared='( *int [A-Za-z]+ = [A-Za-z]+\([A-Za-z, ]*\);)*' tag='int ([A-Za-z]+) = endOfTag\([A-Za-z]+, [A-Za-z]+\);'
  body="$(java "${text}" endOfProtocolLine | flat)"
  has "${body}" 'endOfPairsTag\(' || return 0
  need pairs-check-conditional "${body}" \
    "^[^{]*\{${declared} *${tag} *if \(\2 < 0\) \{ return endOfLine\(text, endOfPairsTag\([A-Za-z]+, [A-Za-z]+\)\); \}" \
    "${text}: endOfProtocolLine does not return the pairs form on a missing tag alone"
}

# Case empty-synthesis-not-recorded: the empty synthesis closes as NO_ANSWER.
empty_not_recorded() {
  every empty-synthesis-not-recorded "$(closes "$1")" 'CoordinatorWire\.NO_ANSWER\)' \
    "${orch}: handleEmptySynthesisResponse does not close with CoordinatorWire.NO_ANSWER"
}

# Case no-best-effort-message: the close carries the fallback text, which ends in noAnswerText.
no_message() {
  local last
  every no-best-effort-message "$(closes "$1")" 'buildFallbackResponse\(' \
    "${orch}: handleEmptySynthesisResponse does not close with buildFallbackResponse"
  last="$(java "${orch}" buildFallbackResponse | flat | grep -oE 'return [^;]*;' | tail -n 1)"
  need no-best-effort-message "${last}" 'DiscussionFacts\.noAnswerText\(' \
    "${orch}: buildFallbackResponse does not end in DiscussionFacts.noAnswerText"
}

# Case second-synthesis: the empty synthesis asks no model again.
second_synthesis() {
  if has "$1" '(^|[^A-Za-z])(synthesize|beginSynthesis|runSynthesis)\(|chatService\.'; then
    arch_fail second-synthesis "${orch}: handleEmptySynthesisResponse asks a model again"
  fi
}

# Cases without-findings-synthesized and without-findings-conditional.
without_findings() {
  local body call='DiscussionFacts\.onlyWithoutFindings\('
  body="$(java "${orch}" storedResultsForSynthesis)"
  if ! has "${body}" "${call}"; then
    arch_fail without-findings-synthesized "${orch}: storedResultsForSynthesis does not test onlyWithoutFindings"
    return
  fi
  need without-findings-synthesized "$(block "${call}" <<<"${body}" | flat)" 'CoordinatorWire\.NO_ANSWER' \
    "${orch}: a discussion without findings does not close as NO_ANSWER"
  need without-findings-conditional "$(flat <<<"${body}")" "if \(${call}[A-Za-z]+(\([A-Za-z]*\))?\)\) \{" \
    "${orch}: onlyWithoutFindings is tested together with another condition"
}

# Case without-findings-conditional, the predicate: only statements, facts, and verdicts or peer answers.
predicate_conditional() {
  local rest
  rest="$(java "${facts}" onlyWithoutFindings | flat | sed -E \
    -e 's/^[^{]*\{//; s/\} *$//' \
    -e 's/statements\(thread\)\.findAny\(\)\.isPresent\(\)//' \
    -e 's/!holdsFacts\(thread\)//' \
    -e 's/thread\.stream\(\)\.noneMatch\([a-z]+ -> OTHER_FINDING_TYPES\.contains\([a-z]+\.type\(\)\)\)//')"
  need without-findings-conditional "${rest}" '^ *return( *&&)* *; *$' \
    "${facts}: onlyWithoutFindings asks something beside statements, facts, verdicts and peer answers"
}

# Case outcome-not-marked: the message says it is no answer, for all four outcomes.
outcome_not_marked() {
  local meta wired name flag mark
  meta="$(java "${orch}" synthesisMetadata)"
  flag="$(grep -oE '[A-Za-z]+ = CoordinatorWire\.isUnanswered\(outcome\);' <<<"${meta}" | head -n 1)"
  flag="${flag%% =*}"
  mark='if \((CoordinatorWire\.isUnanswered\(outcome\)'"${flag:+|${flag}}"')\) \{'
  need outcome-not-marked "$(block "${mark}" <<<"${meta}" | flat)" 'put\(FIELD_OUTCOME, CoordinatorWire\.NO_ANSWER\)' \
    "${orch}: synthesisMetadata does not put NO_ANSWER when isUnanswered holds"
  wired="$(java "${wire}" isUnanswered | flat)"
  for name in NO_ANSWER NO_DATA CAPACITY INFRASTRUCTURE; do
    need outcome-not-marked "${wired}" "(return|\|\|) ${name}\.equals\(outcome\)" "${wire}: isUnanswered does not hold for ${name}"
  done
  if has "${wired}" '&&|![A-Z]'; then arch_fail outcome-not-marked "${wire}: isUnanswered narrows its outcomes"; fi
}

# Case gates-pass. The two event types that carry a close (synthesis, done) may be selected; only no-data events are skipped.
gates_pass() {
  local closed run
  need gates-pass "$(gofn noAnswer | flat)" 'if closedUnanswered\(s\.Events\) \{ return ' "${eval_go}: noAnswer does not test closedUnanswered"
  closed="$(gofn closedUnanswered | flat | sed -E 's/\(ev\.Type == "synthesis" \|\| ev\.Type == "done"\) && //')"
  need gates-pass "${closed}" 'if ev\.Outcome == outcomeNoAnswer && !ev\.NoData \{ return true' \
    "${eval_go}: closedUnanswered skips more than the events holding no data"
  if [ "$(count "${closed}" '(if|continue|switch) ')" -ne 1 ]; then
    arch_fail gates-pass "${eval_go}: closedUnanswered has another way to skip an event"
  fi
  run="$(gofn EvaluateRunAssertion | flat)"
  need gates-pass "${run}" 'if why := noAnswer\(s\); why != ""( && a\.Kind != KindPostReturns200)? \{ return AssertionResult\{[^}]*Passed: false' \
    "${eval_go}: EvaluateRunAssertion does not fail a run that noAnswer gives a reason for"
}

# Case check-made-conditional: publishable has one return, the one that asks isNoAnswer. A lost check is published-unchecked.
check_conditional() {
  local body
  body="$(java "${orch}" publishable | flat)"
  has "${body}" 'ProtocolText\.isNoAnswer\(' || return 0
  if [ "$(count "${body}" 'return[ ;]')" -ne 1 ] ||
    ! has "${body}" 'return ProtocolText\.isNoAnswer\(cleaned\) \? "" : cleaned;'; then
    arch_fail check-made-conditional "${orch}: publishable checks only sometimes"
  fi
}

# Case close-in-code-not-recorded. Allowance other-closes-unchanged: closes such as capacity, infrastructure,
# fallback or ceiling keep their own word, so no other close is required to say NO_ANSWER here.
close_not_recorded() {
  local m=close-in-code-not-recorded failed
  failed="$(java "${orch}" runSynthesis | flat | grep -oE 'catch \(.*')"
  every "${m}" "$(closes "${failed}")" ', answeredAs\(state, [A-Z_]+\)\);' "${orch}: the failure close does not use answeredAs"
  every "${m}" "$(closes "$(code "${orch}" | flat)" | grep -E 'ceilingAnswer\(')" 'ceilingOutcome\(state\)\);' \
    "${orch}: the ceiling close does not use ceilingOutcome"
  need "${m}" "$(java "${orch}" ceilingOutcome | flat)" 'answeredAs\(' "${orch}: ceilingOutcome does not ask answeredAs"
  need "${m}" "$(java "${orch}" answeredAs | flat)" 'return [^|?;]*holdsFindings\(state\) \? outcome : CoordinatorWire\.NO_ANSWER;' \
    "${orch}: answeredAs does not give NO_ANSWER when nothing was found"
}

# Case proving-tests-kept.
tests_kept() {
  local t sources
  sources="$(find . -path ./architecture -prune -o -type f \( -path '*/src/test/*.java' -o -name '*_test.go' \) -print0 |
    xargs -0 -r cat | grep -vE '^[[:space:]]*(//|\*|/\*)')"
  for t in emptyAndProtocolOnlyTextIsNoAnswer textWithAnythingElseIsAnAnswer aProtocolOnlySynthesisIsNeverPublished \
    whenNoContributionHasAFindingThereIsNoSynthesisCall oneContributionWithFindingsRunsSynthesisWhichIsToldOfTheOther \
    aFailedSynthesisWithNothingFoundClosesAsNotAnswered theCeilingWithNothingFoundClosesAsNotAnswered \
    aCallToAnotherCrewWithoutAnAnswerIsNoFinding TestAClosedUnansweredRunPassesNoGate \
    aLongUnclosedPairValueIsScannedOnce; do
    need proving-tests-kept "${sources}" "(void|func) ${t}\(" "the test ${t} is gone"
  done
}

# Case nothing-read: with a file of PATHS missing, no other case is judged.
for p in "${paths[@]}"; do
  [ -f "${p}" ] || arch_fail nothing-read "${p} is missing, so nothing can be checked"
done
if [ "${FAILURES}" -eq 0 ]; then
  empty="$(java "${orch}" handleEmptySynthesisResponse | flat)"
  published_unchecked
  words_only
  pairs_conditional
  empty_not_recorded "${empty}"
  no_message "${empty}"
  second_synthesis "${empty}"
  without_findings
  predicate_conditional
  outcome_not_marked
  gates_pass
  check_conditional
  close_not_recorded
  tests_kept
fi
arch_done
