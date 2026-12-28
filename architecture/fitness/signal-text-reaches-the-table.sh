#!/usr/bin/env bash
# Rule: signal-text-reaches-the-table
# ADL: ASSERT [signal-text-reaches-the-table] what an agent writes in the reply that calls its signal is part of its contribution: it is kept for the turn, made harmless, and posted ahead of the closing reply through the contribution's one cap, and a turn that wrote nothing there posts exactly what it posted before
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: the production-code reader, awk to take Java methods and calls apart, grep to judge them; grep over the test sources.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init signal-text-reaches-the-table "${1:-}"
# The awk readers below index long lines by character, which is quadratic in a multibyte locale.
awk() { LC_ALL=C command awk "$@"; }

base=agent-runtime/src/main/java/ai/kubemoot/agent
chat="${base}/chat/ChatService.java"
turn="${base}/chat/TurnContribution.java"
sub="${base}/nats/DiscussionSubscriber.java"
verdicts="${base}/nats/SignalVerdicts.java"

# flat <file>: the file's code on one line: comments out, and brackets and separators inside literals masked.
flat() {
  F="./$1:" awk '
    index($0, ENVIRON["F"]) == 1 { s = substr($0, length(ENVIRON["F"]) + 1); sub(/^[0-9]+:/, "", s); all = all s "\n" }
    END {
      n = length(all); q = ""; c = 0
      for (i = 1; i <= n; i++) {
        ch = substr(all, i, 1); two = substr(all, i, 2)
        if (c == 1) { if (ch == "\n") { c = 0; out = out " " }; continue }
        if (c == 2) { if (two == "*/") { c = 0; i++ }; continue }
        if (q != "") {
          if (ch == "\\") { out = out "__"; i++; continue }
          if (ch == q) q = ""; else if (ch ~ /[(){};,=]/) ch = "_"
        } else if (two == "//") { c = 1; continue }
        else if (two == "/*") { c = 2; continue }
        else if (ch == "\"" || ch == "\047") q = ch
        out = out (ch == "\n" ? " " : ch)
      }
      gsub(/[ \t]+/, " ", out); print out
    }' <<<"${code}"
}

# The awk functions shared by the readers of a flat text.
# shellcheck disable=SC2016 # awk source, not shell
awk_lib='
  function close_at(s, o,    i, d, ch, a, b) {
    a = substr(s, o, 1); b = (a == "(") ? ")" : "}"
    for (i = o; i <= length(s); i++) { ch = substr(s, i, 1); if (ch == a) d++; else if (ch == b && --d == 0) return i }
    return length(s)
  }
  function find(s, from, name,    rest) {
    rest = substr(s, from)
    while (match(rest, name "\\(")) {
      at = from + RSTART - 1; len = RLENGTH
      if (at == 1 || substr(s, at, 1) == "." || substr(s, at - 1, 1) !~ /[A-Za-z0-9_]/) return at
      from = at + 1; rest = substr(s, from)
    }
    return 0
  }'

# methods <text> <name-regex>: each method declared with that name, one "(params) {body}" per line.
methods() {
  T="$1" N="$2" awk "${awk_lib}"'
    BEGIN {
      s = ENVIRON["T"]; from = 1
      while ((p = find(s, from, ENVIRON["N"]))) {
        o = p + len - 1; e = close_at(s, o); from = o + 1
        name = substr(s, p, len - 1)
        if (substr(s, p - 1, 1) == "." || name ~ /^(if|for|while|switch|catch|synchronized)$/) continue
        if (!match(substr(s, e + 1), /^ *(throws [A-Za-z0-9_., ]+)?\{/)) continue
        b = e + RLENGTH; print substr(s, o, close_at(s, b) - o + 1)
      }
    }'
}

# calls <text> <name-regex>: the arguments of each call of that name, one per line.
calls() {
  T="$1" N="$2" awk "${awk_lib}"'
    BEGIN {
      s = ENVIRON["T"]; from = 1
      while ((p = find(s, from, ENVIRON["N"]))) {
        o = p + len - 1; e = close_at(s, o); from = o + 1
        print substr(s, o + 1, e - o - 1)
      }
    }'
}

# without <text> <name-regex> [needed]: the text with each call of that name (holding needed) taken out.
without() {
  T="$1" N="$2" K="${3:-}" awk "${awk_lib}"'
    BEGIN {
      s = ENVIRON["T"]; from = 1
      while ((p = find(s, from, ENVIRON["N"]))) {
        o = p + len - 1; e = close_at(s, o)
        if (ENVIRON["K"] != "" && index(substr(s, o, e - o), ENVIRON["K"]) == 0) { from = o + 1; continue }
        s = substr(s, 1, p - 1) "_cut_" substr(s, e + 1); from = p
      }
      print s
    }'
}

# inline <body>: the body with each local's value put where the local is used.
inline() {
  T="$1" awk '
    function subst(s, v, x,    out) {
      s = " " s " "
      while (match(s, "[^A-Za-z0-9_.]" v "[^A-Za-z0-9_(]")) {
        out = out substr(s, 1, RSTART) x
        s = substr(s, RSTART + RLENGTH - 1)
      }
      out = out s; return substr(out, 2, length(out) - 2)
    }
    function statement(s,    v, x) {
      for (v in val) s = subst(s, v, val[v])
      if (match(s, /^ *(final )?([A-Za-z][A-Za-z0-9_<>.]* )?[a-z][A-Za-z0-9_]* = /)) {
        x = substr(s, RLENGTH + 1); v = substr(s, 1, RLENGTH - 3); sub(/.* /, "", v)
        val[v] = x; return ""
      }
      return s
    }
    BEGIN {
      s = ENVIRON["T"]
      while (match(s, /[;{}]/)) {
        p = RSTART
        out = out statement(substr(s, 1, p - 1)) substr(s, p, 1)
        s = substr(s, p + 1)
      }
      print out statement(s)
    }'
}

# arg <arguments> <n|last>: one top-level argument.
arg() {
  T="$1" W="$2" awk '
    BEGIN {
      s = ENVIRON["T"]; n = 1
      for (i = 1; i <= length(s); i++) {
        ch = substr(s, i, 1)
        if (ch ~ /[([{]/) d++; else if (ch ~ /[])}]/) d--
        if (ch == "," && d == 0) n++; else a[n] = a[n] ch
      }
      x = a[ENVIRON["W"] == "last" ? n : ENVIRON["W"]]; sub(/^ +/, "", x); print x
    }'
}

has() { grep -qE -- "$1" <<<"$2"; }
returns() { grep -oE '(^|[;{}) ])return [^;]*' <<<"$1" | sed -E 's/^.?return //'; }
method() { inline "$(methods "$1" "$2")"; }

# signal-text-reaches-the-table/nothing-read
missing=0
for file in "${chat}" "${turn}" "${sub}" "${verdicts}"; do
  [ -f "${file}" ] || { arch_fail nothing-read "${file} is missing, so nothing was checked"; missing=1; }
done
if ! code="$(arch_read_production_code)" && [ "${missing}" -eq 0 ]; then
  arch_fail nothing-read "no production code was read, so nothing was checked"
  missing=1
fi
[ "${missing}" -eq 0 ] || arch_done

chat_code="$(flat "${chat}")"
turn_code="$(flat "${turn}")"
sub_code="$(flat "${sub}")"
verdict_code="$(flat "${verdicts}")"
reply="$(method "${sub_code}" publishFromReplyText)"
keep="$(method "${chat_code}" keepSignalText)"
join='TurnContribution\.join\('

# signal-text-reaches-the-table/closing-reply-alone
# beside_join <text>: it holds a join whose first argument comes from beside.
beside_join() {
  local a
  while IFS= read -r a; do
    has 'beside' "$(arg "${a}" 1)" && return 0
  done < <(calls "$1" 'TurnContribution\.join')
  return 1
}
reply_joins() {
  local a text
  beside_join "${reply}" || arch_fail closing-reply-alone "${sub}: publishFromReplyText never joins the result's beside"
  while IFS= read -r a; do
    text="$(arg "${a}" 1)"
    beside_join "${text}" || arch_fail closing-reply-alone "${sub}: publishFromReplyText gives contribution a text without beside: ${text}"
  done < <(calls "${reply}" contribution)
  while IFS= read -r a; do
    has 'SIGNAL_AGREE' "$(arg "${a}" 3)" || continue
    text="$(arg "${a}" 4)"
    has "(^|[^A-Za-z0-9_])contribution\(|${join}" "${text}" ||
      arch_fail closing-reply-alone "${sub}: publishFromReplyText publishes an agree from the closing reply alone: ${text}"
  done < <(calls "${reply}" publishSignal)
}
finding_joins() {
  local m body
  for m in contribution after; do
    body="$(method "${verdict_code}" "${m}")"
    beside_join "${body}" || arch_fail closing-reply-alone "${verdicts}: Finding.${m} leaves beside out"
  done
}
verdict_finding() {
  local a built=0
  while IFS= read -r a; do
    has 'result\.' "${a}" || continue
    built=1
    has 'result\.beside\(\)' "$(arg "${a}" 4)" ||
      arch_fail closing-reply-alone "${sub}: publishVerdict builds the Finding without the result's beside: ${a}"
  done < <(calls "$(method "${sub_code}" publishVerdict)" 'new SignalVerdicts\.Finding')
  [ "${built}" -eq 1 ] || arch_fail closing-reply-alone "${sub}: publishVerdict builds no Finding from the result"
}
no_contribution_judgement() {
  local body rest
  body="$(method "${sub_code}" hasNoContributionToPublish)"
  [ -n "${body}" ] || arch_fail closing-reply-alone "${sub}: hasNoContributionToPublish is missing"
  rest="$(without "${body}" 'TurnContribution\.join' 'beside')"
  ! has '\.response\(\)[^=!]|\.response\(\)$|\.response\(\) *[!=]= *""' "${rest}" ||
    arch_fail closing-reply-alone "${sub}: hasNoContributionToPublish judges the response without beside"
}
reply_joins
finding_joins
verdict_finding
no_contribution_judgement

# signal-text-reaches-the-table/text-not-kept
has 'keepSignalText\(' "$(methods "${chat_code}" executeToolCalls)" ||
  arch_fail text-not-kept "${chat}: executeToolCalls does not call keepSignalText"
loop="$(method "${chat_code}" callWithToolLoop)"
has 'withSignalText\(' "${loop}" || arch_fail text-not-kept "${chat}: callWithToolLoop never calls withSignalText"
while IFS= read -r value; do
  [ -z "${value}" ] || has '(withSignalText|callWithToolLoop)\(' "${value}" ||
    arch_fail text-not-kept "${chat}: callWithToolLoop returns a result not passed through withSignalText: ${value}"
done < <(returns "${loop}")
built=0
while IFS= read -r a; do
  built=1
  has '\.beside\(\)' "$(arg "${a}" last)" ||
    arch_fail text-not-kept "${chat}: directLlmCallForCaller builds the ChatResult without the loop's kept text"
done < <(calls "$(method "${chat_code}" directLlmCallForCaller)" 'new ChatResult')
[ "${built}" -eq 1 ] || arch_fail text-not-kept "${chat}: directLlmCallForCaller builds no ChatResult"

# signal-text-reaches-the-table/other-tools-text
adds='signalTexts\.(add|addAll|addFirst|addLast|set)\('
all="$(grep -oE "${adds}" <<<"${chat_code}" | grep -c .)"
inside="$(grep -oE "${adds}" <<<"$(methods "${chat_code}" keepSignalText)" | grep -c .)"
[ "${all}" -eq "${inside}" ] || arch_fail other-tools-text "${chat}: signalTexts is added to outside keepSignalText"
# guards_first: the first "if" returns for a reply with no call the signal scope handles, before anything is kept.
guards_first() {
  local body="$1" before cond
  before="${body%%if (*}"
  [ "${before}" != "${body}" ] || return 1
  has 'signalTexts' "${before}" && return 1
  cond="$(arg "$(calls "${body}" 'if ' | head -n 1)" 1)"
  has 'noneMatch\(.*\.handles\(|!.*anyMatch\(.*\.handles\(' "${cond}" || return 1
  has '&&' "${cond}" && return 1
  has '^if \([^{;]*\) *(\{ *)?return;' "if (${body#*if (}"
}
guards_first "$(methods "${chat_code}" keepSignalText)" ||
  arch_fail other-tools-text "${chat}: keepSignalText does not return first for a reply with no signal call"

# signal-text-reaches-the-table/cap-bypassed
cap="$(method "${sub_code}" contribution)"
capped="$(without "${cap}" truncate STATEMENT_MAX_CHARS)"
if [ "${capped}" = "${cap}" ] || has '(^|[;{}) ])return [^;]*([^A-Za-z0-9_.]|^)statement([^A-Za-z0-9_]|$)' "${capped}"; then
  arch_fail cap-bypassed "${sub}: contribution does not cut its statement at STATEMENT_MAX_CHARS"
fi
# uncapped <where> <text> <publisher-regex>: a joined text returned or published with no contribution around it.
uncapped() {
  local rest out
  rest="$(without "$2" '(DiscussionSubscriber\.contribution|contribution)')"
  out="$(returns "${rest}"; calls "${rest}" "$3")"
  ! has "${join}" "${out}" || arch_fail cap-bypassed "$1 publishes a joined text without contribution around it"
}
uncapped "${sub}: publishFromReplyText" "${reply}" publishSignal
while IFS= read -r body; do
  uncapped "${verdicts}" "$(inline "${body}")" '(verdict|new Verdict)'
done < <(methods "${verdict_code}" '[a-z][A-Za-z0-9_]*')
! has "${join}" "$(calls "$(without "${verdict_code}" 'DiscussionSubscriber\.contribution')" '(verdict|new Verdict)')" ||
  arch_fail cap-bypassed "${verdicts} publishes a joined text without contribution around it"

# signal-text-reaches-the-table/not-neutralized
while IFS= read -r a; do
  if ! has 'TurnContribution\.carried\(' "${a}" || has '\.text\(\)' "$(without "${a}" 'TurnContribution\.carried')"; then
    arch_fail not-neutralized "${chat}: keepSignalText keeps a text that did not come from TurnContribution.carried: ${a}"
  fi
done < <(calls "${keep}" 'signalTexts\.(add|addAll|addFirst|addLast)')
# with_helpers <expression>: it and the bodies of this file's methods it calls, two deep.
with_helpers() {
  local seen="$1" name _
  for _ in 1 2; do
    while IFS= read -r name; do
      [ -z "${name}" ] || seen="${seen} $(method "${turn_code}" "${name}")"
    done < <(grep -oE '(^|[^.A-Za-z0-9_])[a-z][A-Za-z0-9_]*\(' <<<"${seen}" | sed -E 's/^[^a-z]*//; s/\($//' | grep -vx carried | sort -u)
  done
  printf '%s\n' "${seen}"
}
kept=0
while IFS= read -r value; do
  [ -n "${value}" ] && [ "${value}" != '""' ] || continue
  kept=1
  full="$(with_helpers "${value}")"
  has 'THINK_BLOCK\.matcher\(.*\.replaceAll\(' "${full}" || arch_fail not-neutralized "${turn}: carried does not take out reasoning blocks"
  has 'defuseMarkers\(' "${full}" || arch_fail not-neutralized "${turn}: carried does not defuse the markers"
  has '\.replace(All)?\( *(CallManifest\.)?NO_CALL_PREFIX' "${full}" || arch_fail not-neutralized "${turn}: carried does not make the NO_CALL_PREFIX line harmless"
done < <(returns "$(method "${turn_code}" carried)")
[ "${kept}" -eq 1 ] || arch_fail not-neutralized "${turn}: carried returns no carried text"

# signal-text-reaches-the-table/markers-read-from-carried-text
words='NOTHING_TO_ADD|TOOL_GAP|CONCERN'
# tests_of <text>: each string test that names a marker word, with the whole expression it is asked of.
tests_of() {
  T="$1" W="${words}" awk "${awk_lib}"'
    function start_of(s, i,    d, ch) {
      for (; i > 0; i--) {
        ch = substr(s, i, 1)
        if (ch == ")") d++
        else if (ch == "(") { if (d == 0) break; d-- }
        else if (d == 0 && ch !~ /[A-Za-z0-9_.]/) break
      }
      return i + 1
    }
    BEGIN {
      s = ENVIRON["T"]; from = 1
      op = "\\.(contains|startsWith|endsWith|indexOf|matches|regionMatches|equals|equalsIgnoreCase)"
      while ((p = find(s, from, op))) {
        o = p + len - 1; e = close_at(s, o); from = o + 1
        b = start_of(s, p - 1); x = substr(s, b, e - b + 1)
        if (x ~ ENVIRON["W"]) print x
      }
    }'
}
tested="$(tests_of "${reply}"; calls "${reply}" statedConcern)"
! has 'beside' "${tested}" ||
  arch_fail markers-read-from-carried-text "${sub}: publishFromReplyText reads a marker word from a text that holds beside"

# signal-text-reaches-the-table/nothing-beside-unchanged (an empty or blank test beside the null test)
unchanged() {
  local body cond value params first second
  body="$(method "${turn_code}" join)"
  params="$(arg "${body#(}" 1)"
  first="${params##* }"
  params="${body%%)*}"
  second="${params##* }"
  [[ "${body#*\{}" =~ ^[\ \;]*if\ \( ]] || return 1
  cond="$(calls "${body}" 'if ' | head -n 1)"
  has "${first} == null" "${cond}" || return 1
  has "${first}(\.strip\(\)|\.trim\(\))?\.(isEmpty\(\)|isBlank\(\)|length\(\) == 0)" "${cond}" || return 1
  has '&&' "${cond}" && return 1
  value="$(returns "${body#*if (}" | head -n 1 | tr -d ' ()')"
  [[ "${value}" == "${second}" || "${value}" == "${second}==null?\"\":${second}" || "${value}" == "Objects.toString${second},\"\"" ]]
}
unchanged || arch_fail nothing-beside-unchanged "${turn}: join does not return the closing reply as it is when nothing stands beside it"

# signal-text-reaches-the-table/proving-tests-kept
# A method of that name in a test source; its annotations are not judged.
for t in theTextBesideTheSignalIsKeptApartFromTheClosingReply textBesideAnotherToolCallIsNotCarried \
  anAgreePostsTheCarriedTextThenTheClosingReplyThenTheFiles nothingBesideTheCallPostsWhatItPostedBefore \
  theCarriedTextIsCutByTheStatementsOneLimit carriedTextCannotPoseAsALineTheRuntimeWrites \
  carriedTextCannotForgeTheOpeningWords anEmptyClosingReplyIsNotRetriedWhenTheFindingWasWritten \
  aClosingReplyThatHoldsTheWholeCarriedTextIsPostedAlone; do
  decls="$(grep -rhE "^[[:space:]]*(@[A-Za-z0-9_.]+(\([^()]*\))?[[:space:]]*)*([][A-Za-z0-9_<>.]+[[:space:]]+)+${t}\(" agent-runtime/src/test --include='*.java' 2>/dev/null |
    grep -cvE '^[[:space:]]*(return|new|else|throw) ' || true)"
  [ "${decls}" -gt 0 ] || arch_fail proving-tests-kept "the test ${t} is gone"
done
arch_done
