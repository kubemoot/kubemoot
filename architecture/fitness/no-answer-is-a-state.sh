#!/usr/bin/env bash
# Rule: no-answer-is-a-state
# ADL: ASSERT [no-answer-is-a-state] a published answer never consists only of table-protocol lines, which are bracket tags named with a word of the table itself: a synthesis result that is empty or holds only such lines, a discussion whose contributions all lack findings, and a failed or overrun synthesis with nothing found, close as not answered with a message that says what could not be answered and a way around it, or with the reason when the signals name a capacity or infrastructure one, without a second synthesis call, and a fitness trial that closed so passes no gate
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: awk over the flattened bodies of the named Java and Go functions, read through arch_read_production_code; the test sources through find.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init no-answer-is-a-state "${1:-}"

nats=agent-runtime/src/main/java/ai/kubemoot/agent/nats
protocol=agent-runtime/src/main/java/ai/kubemoot/agent/chat/ProtocolText.java
orch=${nats}/DiscussionOrchestrator.java
wire=${nats}/CoordinatorWire.java
facts=${nats}/DiscussionFacts.java
evalgo=operator/pkg/fitnessscript/evaluate.go

# nothing-read: a missing file of PATHS fails this case, and no other case is judged.
for f in "${protocol}" "${orch}" "${wire}" "${facts}" "${evalgo}"; do
  [ -f "${f}" ] || arch_fail nothing-read "${f} is missing, so nothing was checked"
done
[ "${FAILURES}" -eq 0 ] || arch_done

# Joins source lines into one, without comments; brackets and operators inside a literal become "_".
# shellcheck disable=SC2016 # an awk program: its $0 is awk's
FLATTEN='
function lit(c) { return index("(){};,&|?:=<>!", c) ? "_" : c }
{
  n = length($0); out = ""
  for (i = 1; i <= n; i++) {
    c = substr($0, i, 1); two = substr($0, i, 2)
    if (block) { if (two == "*/") { block = 0; i++ } }
    else if (q != "") {
      if (c == "\\" && q != "\140") { out = out c lit(substr($0, i + 1, 1)); i++ }
      else if (c == q) { out = out c; q = "" }
      else out = out lit(c)
    }
    else if (two == "//") break
    else if (two == "/*") { block = 1; i++ }
    else { if (c == "\"" || c == "\047" || c == "\140") q = c; out = out c }
  }
  if (q != "\140") q = ""
  printf "%s ", out
}
END { print "" }'

# Readers of a flattened text (in TEXT). mode: body NAME (each declaration as "(params) {body}"), calls NAME (the
# arguments of each call), ifs (each if as condition<TAB>block), split SEP (the top-level parts).
# shellcheck disable=SC2016 # an awk program: its $0 is awk's
READ='
function close_at(s, i, o, c,   d, x) {
  for (d = 0; i <= length(s); i++) { x = substr(s, i, 1); if (x == o) d++; else if (x == c && --d == 0) return i }
  return length(s)
}
function trim(s) { gsub(/^[ \t]+|[ \t]+$/, "", s); return s }
function each_named(s, name, want,   re, p, open, shut, rest, b) {
  re = "(^|[^A-Za-z0-9_])" name "[ ]*[(]"
  while (match(s, re)) {
    p = RSTART; open = RSTART + RLENGTH - 1; shut = close_at(s, open, "(", ")")
    rest = substr(s, shut + 1)
    b = 0
    if (match(rest, /^[ ]*(throws [A-Za-z0-9_., ]+)?[{]/)) b = shut + RLENGTH
    else if (substr(s, 1, p) ~ /func[ ]*([(][^()]*[)])?[ ]*$/ && match(rest, /^[^{};=]*[{]/)) b = shut + RLENGTH
    if (b && want == "body") print substr(s, open, shut - open + 1) " " substr(s, b, close_at(s, b, "{", "}") - b + 1)
    if (!b && want == "calls") print trim(substr(s, open + 1, shut - open - 1))
    s = substr(s, open + 1)
  }
}
function ifs(s,   open, shut, cond, rest, b, e) {
  while (match(s, /(^|[^A-Za-z0-9_])if[ ]+|(^|[^A-Za-z0-9_])if[(]/)) {
    s = substr(s, RSTART + RLENGTH - (substr(s, RSTART + RLENGTH - 1, 1) == "(" ? 1 : 0))
    if (lang == "go") { b = index(s, "{"); cond = substr(s, 1, b - 1) }
    else {
      shut = close_at(s, 1, "(", ")"); cond = substr(s, 2, shut - 2)
      rest = substr(s, shut + 1); b = shut + index(rest, "{")
      if (rest !~ /^[ ]*[{]/) { e = index(rest, ";"); print trim(cond) "\t" trim(substr(rest, 1, e)); continue }
    }
    print trim(cond) "\t" substr(s, b, close_at(s, b, "{", "}") - b + 1)
  }
}
function parts(s, sep,   i, d, x, last) {
  last = 1
  for (i = 1; i <= length(s); i++) {
    x = substr(s, i, 1)
    if (x == "(" || x == "{") d++
    else if (x == ")" || x == "}") d--
    else if (!d && substr(s, i, length(sep)) == sep) { print trim(substr(s, last, i - last)); last = i + length(sep) }
  }
  print trim(substr(s, last))
}
{ s = s $0 }
END {
  if (mode == "ifs") ifs(s); else if (mode == "split") parts(s, arg); else each_named(s, arg, mode)
}'

code="$(arch_read_production_code)" || code=""
flat() { awk -v p="./$1:" 'index($0, p) == 1' <<<"${code}" | sed -E 's/^[^:]*:[0-9]+://' | awk "${FLATTEN}"; }
rd() { awk -v mode="$1" -v arg="${3:-}" -v lang="${4:-java}" "${READ}" <<<"$2"; }
body() { rd body "$1" "$2"; }
calls() { rd calls "$1" "$2"; }
has() { grep -qE -e "$2" <<<"$1"; }
last_arg() { rd split "$1" , | tail -n 1; }
# value_of <text> <name>: what a local of that name is assigned, else the name itself.
value_of() {
  local v=""
  [[ "$2" =~ ^[A-Za-z_]+$ ]] && v="$(grep -oE "[^A-Za-z0-9_.]$2 *= *[^;]*;" <<<"$1" | head -n 1 | sed -E 's/^[^=]*= *//; s/;$//')"
  printf '%s\n' "${v:-$2}"
}

orch_flat="$(flat "${orch}")"
run="$(body "${orch_flat}" runSynthesis)"
direct="$(body "${orch_flat}" completeDirectAnswer)"
revise="$(body "${orch_flat}" reviseDraft)"
publish="$(body "${orch_flat}" publishable)"
empty="$(body "${orch_flat}" handleEmptySynthesisResponse)"
fallback="$(body "${orch_flat}" buildFallbackResponse)"
stored="$(body "${orch_flat}" storedResultsForSynthesis)"
metadata="$(body "${orch_flat}" synthesisMetadata)"
ceiling="$(body "${orch_flat}" ceilingOutcome)"
answered="$(body "${orch_flat}" answeredAs)"

# published-unchecked: the three writers take their text from publishable, which asks ProtocolText.isNoAnswer.
takes_from_publishable() {
  local total inside
  has "$2" 'publishable *\(' || { arch_fail published-unchecked "${orch}: $1 does not take its text from publishable"; return; }
  total="$(grep -oE '\.text\(\)' <<<"$2" | wc -l)"
  inside="$(grep -oE 'publishable *\( *[A-Za-z_]+\.text\(\)' <<<"$2" | wc -l)"
  [ "${total}" -eq "${inside}" ] || arch_fail published-unchecked "${orch}: $1 uses a model text that did not pass publishable"
}
takes_from_publishable runSynthesis "${run}"
takes_from_publishable completeDirectAnswer "${direct}"
takes_from_publishable reviseDraft "${revise}"
brief="$(grep -oE '^\([^)]*\)' <<<"${direct}" | grep -oE 'String [A-Za-z_]+' | tail -n 1 | awk '{print $2}')"
if [ -n "${brief}" ] && has "${direct}" 'publishable *\('; then
  uses="$(sed -E 's/^\([^)]*\)//' <<<"${direct}" | grep -owF "${brief}" | wc -l)"
  inside="$(grep -oE "publishable *\( *${brief}[^A-Za-z0-9_]" <<<"${direct}" | wc -l)"
  [ "${uses}" -eq "${inside}" ] || arch_fail published-unchecked "${orch}: completeDirectAnswer uses ${brief} without publishable"
fi
has "${publish}" 'ProtocolText\.isNoAnswer *\(' || arch_fail published-unchecked "${orch}: publishable does not ask ProtocolText.isNoAnswer"

# check-made-conditional: publishable returns only in the one line that asks isNoAnswer of the cleaned text alone.
check_publishable() {
  local returns param
  has "${publish}" 'ProtocolText\.isNoAnswer *\(' || return 0
  returns="$(grep -oE '(^|[^A-Za-z0-9_])return[^;]*;' <<<"${publish}")"
  param="$(grep -oE 'String [A-Za-z_]+' <<<"${publish}" | head -n 1 | awk '{print $2}')"
  if [ "$(grep -c . <<<"${returns}")" -ne 1 ] ||
    ! has "${returns}" 'return *ProtocolText\.isNoAnswer *\( *([A-Za-z_]+) *\) *\? *"" *: *\1 *;' ||
    has "${returns}" "isNoAnswer *\( *${param} *\)"; then
    arch_fail check-made-conditional "${orch}: publishable returns other than by asking isNoAnswer of the cleaned text alone"
  fi
}
check_publishable

# The closes of handleEmptySynthesisResponse (a close in code with another outcome elsewhere is allowed: other-closes-unchanged).
closes="$(calls "${empty}" 'close(Thread|With)')"
not_recorded=0
told=0
while IFS= read -r args; do
  [ -n "${args}" ] || continue
  has "$(last_arg "${args}")" '^(CoordinatorWire\.)?NO_ANSWER$' || not_recorded=1
  text="$(rd split "${args}" , | sed -n 3p)"
  has "$(value_of "${empty}" "${text%% *}") ${text}" 'buildFallbackResponse *\(' || told=1
done <<<"${closes}"
# empty-synthesis-not-recorded
if [ -z "${closes}" ] || [ "${not_recorded}" -ne 0 ]; then
  arch_fail empty-synthesis-not-recorded "${orch}: handleEmptySynthesisResponse does not close with CoordinatorWire.NO_ANSWER"
fi
# no-best-effort-message
if [ -z "${closes}" ] || [ "${told}" -ne 0 ]; then
  arch_fail no-best-effort-message "${orch}: handleEmptySynthesisResponse does not close with the text of buildFallbackResponse"
fi
last_return="$(grep -oE '(^|[^A-Za-z0-9_])return [^;]*;' <<<"${fallback}" | tail -n 1)"
has "${last_return}" 'DiscussionFacts\.noAnswerText *\(' ||
  arch_fail no-best-effort-message "${orch}: buildFallbackResponse does not end in DiscussionFacts.noAnswerText"
# second-synthesis
if has "${empty}" '(^|[^A-Za-z0-9_])(synthesize|beginSynthesis|runSynthesis) *\(|chatService[A-Za-z0-9_().]*\.[A-Za-z]*([Cc]hat|Llm|LLM)[A-Za-z]* *\('; then
  arch_fail second-synthesis "${orch}: handleEmptySynthesisResponse asks a model again"
fi

# without-findings-synthesized and without-findings-conditional (the condition in storedResultsForSynthesis).
tested=0
closed=0
while IFS=$'\t' read -r cond block; do
  cond="$(value_of "${stored}" "${cond}")"
  has "${cond}" 'DiscussionFacts\.onlyWithoutFindings *\(' || continue
  tested=1
  while IFS= read -r args; do
    has "$(last_arg "${args}")" '^(CoordinatorWire\.)?NO_ANSWER$' && closed=1
  done <<<"$(calls "${block}" 'close(Thread|With)')"
  if [ "$(rd split "${cond}" '&&' | grep -c .)" -ne 1 ] || [ "$(rd split "${cond}" '||' | grep -c .)" -ne 1 ] ||
    ! has "${cond}" '^DiscussionFacts\.onlyWithoutFindings *\(.*\)$'; then
    arch_fail without-findings-conditional "${orch}: onlyWithoutFindings is tested together with another condition: ${cond}"
  fi
done <<<"$(rd ifs "${stored}")"
if [ "${tested}" -eq 0 ] || [ "${closed}" -eq 0 ]; then
  arch_fail without-findings-synthesized "${orch}: storedResultsForSynthesis does not close as NO_ANSWER when DiscussionFacts.onlyWithoutFindings holds"
fi
# onlyWithoutFindings asks only for a statement, for facts, and for a verdict or a peer answer.
only="$(body "$(flat "${facts}")" onlyWithoutFindings)"
expr="$(sed -nE 's/^\([^)]*\) *\{ *return +([^;]*); *\}$/\1/p' <<<"${only}")"
extra="$(rd split "${expr}" '&&' | sed 's/->//g' |
  grep -vE '^!? *[A-Za-z_.]*([Ss]tatements|[Hh]oldsFacts) *\(|OTHER_FINDING|[Vv]erdict|VERDICT|[Pp]eer|PEER' || true)"
if [ -z "${expr}" ] || [ -n "${extra}" ] || [ "$(rd split "${expr}" '||' | grep -c .)" -ne 1 ] || has "${expr//->/}" '[<>]|==|!=|\?'; then
  arch_fail without-findings-conditional "${facts}: onlyWithoutFindings asks something beside statements, facts and verdicts or peer answers"
fi

# outcome-not-marked
marked=0
while IFS=$'\t' read -r cond block; do
  has "$(value_of "${metadata}" "${cond}")" '^(CoordinatorWire\.)?isUnanswered *\([^()]*\)$' || continue
  has "${block}" 'put *\([^;]*OUTCOME[^;]*, *(CoordinatorWire\.)?NO_ANSWER *\)' && marked=1
done <<<"$(rd ifs "${metadata}")"
[ "${marked}" -eq 1 ] ||
  arch_fail outcome-not-marked "${orch}: synthesisMetadata does not put CoordinatorWire.NO_ANSWER when isUnanswered holds"
unanswered="$(body "$(flat "${wire}")" isUnanswered)"
if ! has "${unanswered}" 'NO_ANSWER' || ! has "${unanswered}" 'NO_DATA' || has "${unanswered}" '&&|!'; then
  arch_fail outcome-not-marked "${wire}: isUnanswered does not hold for both NO_ANSWER and NO_DATA"
fi

# gates-pass
go_flat="$(flat "${evalgo}")"
no_answer="$(rd body "${go_flat}" noAnswer)"
skipper="$(rd body "${go_flat}" closedUnanswered)"
gate="$(rd body "${go_flat}" EvaluateRunAssertion)"
has "$(rd ifs "${no_answer}" '' go | cut -f1)" '^closedUnanswered *\([^()]*\)$' ||
  arch_fail gates-pass "${evalgo}: noAnswer does not test closedUnanswered"
# part_allowed <conjunct>: the outcome test, the choice of both closing events, or the mark of no data.
part_allowed() {
  has "$1" '^![A-Za-z]+\.NoData$|^[A-Za-z]+\.Outcome *== *(outcomeNoAnswer|"no_answer")$' && return 0
  has "$1" '\.Type *== *"synthesis"' && has "$1" '\.Type *== *"done"' && ! has "$1" '&&'
}
skips_more() {
  local cond block part
  has "${skipper}" 'return true' || return 0
  while IFS=$'\t' read -r cond block; do
    has "${cond}" '^[A-Za-z]+\.NoData$' && continue
    has "${block}" '(^|[^A-Za-z])(continue|break)([^A-Za-z]|$)|return false' && return 0
    while IFS= read -r part; do
      part_allowed "${part}" || return 0
    done <<<"$(rd split "${cond}" '&&')"
  done <<<"$(rd ifs "${skipper}" '' go)"
  return 1
}
skips_more && arch_fail gates-pass "${evalgo}: closedUnanswered skips more than the events marked as holding no data"
# A run with a reason fails; only the assertion on the POST itself may be exempt.
gate_fails() {
  local cond block why rest
  while IFS=$'\t' read -r cond block; do
    why="$(sed -nE 's/^([A-Za-z_]+) *:?= *noAnswer *\([^()]*\) *;.*/\1/p' <<<"${cond}")"
    [ -n "${why}" ] || why="$(grep -oE '[A-Za-z_]+ *:?= *noAnswer *\(' <<<"${gate}" | head -n 1 | grep -oE '^[A-Za-z_]+')"
    if [ -z "${why}" ] || ! has "${block}" 'return [^}]*Passed: *false'; then continue; fi
    rest="$(rd split "${cond##*;}" '&&' | grep -vE '^[A-Za-z]+\.Kind *!= *KindPostReturns200$')"
    [ "${rest}" = "${why} != \"\"" ] && return 0
  done <<<"$(rd ifs "${gate}" '' go)"
  return 1
}
gate_fails || arch_fail gates-pass "${evalgo}: EvaluateRunAssertion does not fail a run for which noAnswer gives a reason"

# close-in-code-not-recorded
recorded_by() { # <closeThread arguments> <method>
  has "$(last_arg "$1")" "^$2 *\(.*\)$"
}
failed=0
failure_closes=0
rest="${run}"
while [[ "${rest}" =~ catch[[:space:]]*\( ]]; do
  rest="${rest#*catch}"
  while IFS= read -r args; do
    [ -n "${args}" ] || continue
    failure_closes=1
    recorded_by "${args}" answeredAs || failed=1
  done <<<"$(calls "${rest%%catch*}" 'close(Thread|With)')"
done
if [ "${failure_closes}" -eq 0 ] || [ "${failed}" -ne 0 ]; then
  arch_fail close-in-code-not-recorded "${orch}: the failure close of runSynthesis does not take its outcome from answeredAs"
fi
ceiling_closes="$(calls "${orch_flat}" closeThread | grep -E 'ceilingAnswer *\(' || true)"
[ -n "${ceiling_closes}" ] || arch_fail close-in-code-not-recorded "${orch}: no ceiling close with ceilingAnswer"
while IFS= read -r args; do
  [ -z "${args}" ] || recorded_by "${args}" ceilingOutcome ||
    arch_fail close-in-code-not-recorded "${orch}: the ceiling close does not take its outcome from ceilingOutcome"
done <<<"${ceiling_closes}"
has "${ceiling}" 'answeredAs *\(' || arch_fail close-in-code-not-recorded "${orch}: ceilingOutcome does not ask answeredAs"
if ! has "${answered}" 'holdsFindings *\([^;?|]*\? *[A-Za-z_.]+ *: *(CoordinatorWire\.)?NO_ANSWER *;|if *\(.*! *holdsFindings *\([^;{]*\{? *return (CoordinatorWire\.)?NO_ANSWER *;'; then
  arch_fail close-in-code-not-recorded "${orch}: answeredAs does not give CoordinatorWire.NO_ANSWER when nothing was found"
fi

# proving-tests-kept: a method or function of each name stands in the test sources.
tests="$(find . \( -name node_modules -o -name .git -o -path ./architecture \) -prune -o -type f \
  \( -path '*/src/test/*.java' -o -name '*_test.go' \) -print0 |
  xargs -0 -r grep -shE '^[[:space:]]*[^/*[:space:]].*(void|func)[[:space:]]|^[[:space:]]*(void|func)[[:space:]]' -- || true)"
for t in emptyAndProtocolOnlyTextIsNoAnswer textWithAnythingElseIsAnAnswer aProtocolOnlySynthesisIsNeverPublished \
  whenNoContributionHasAFindingThereIsNoSynthesisCall oneContributionWithFindingsRunsSynthesisWhichIsToldOfTheOther \
  aFailedSynthesisWithNothingFoundClosesAsNotAnswered theCeilingWithNothingFoundClosesAsNotAnswered \
  aCallToAnotherCrewWithoutAnAnswerIsNoFinding TestAClosedUnansweredRunPassesNoGate; do
  has "${tests}" "(void|func)[[:space:]]+${t}[[:space:]]*\(" || arch_fail proving-tests-kept "the test ${t} is gone"
done
arch_done
