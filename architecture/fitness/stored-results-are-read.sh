#!/usr/bin/env bash
# Rule: stored-results-are-read
# ADL: ASSERT [stored-results-are-read] a stored tool result that the table was not shown and no reader read is never taken as evidence without the table knowing: before a settled phase goes on to the answer the coordinator decides, once per question and by its own model call, which unread results get a reader and who reads each; a result counts as read only after a successful read call on it; and what stays unread, or was read in a reading that gave no finding, is stated to the coordinator so the answer says what it does not know
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: the production-code reader, with awk and grep over Java method bodies; reading.md and the test sources are read directly, having no reader.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init stored-results-are-read "${1:-}"

nats=agent-runtime/src/main/java/ai/kubemoot/agent/nats
chatdir=agent-runtime/src/main/java/ai/kubemoot/agent/chat
round=${nats}/ReadingRound.java
rstate=${nats}/ReadState.java
decision=${nats}/ReadingDecision.java
order=${nats}/ReadingOrder.java
unread=${nats}/UnreadResults.java
orch=${nats}/DiscussionOrchestrator.java
sub=${nats}/DiscussionSubscriber.java
reducer=${nats}/CoordinatorStateReducer.java
manifest=${nats}/ManifestText.java
chat=${chatdir}/ChatService.java
scope=${chatdir}/ReadingScope.java
words=operator/chart/kubemoot-operator/prompts/kubemoot/reading.md

# stored-results-are-read/nothing-read
missing=0
for f in "${round}" "${rstate}" "${decision}" "${order}" "${unread}" "${orch}" "${sub}" "${reducer}" "${manifest}" "${chat}" "${scope}" "${words}"; do
  [ -f "${f}" ] && continue
  arch_fail nothing-read "${f} is missing, so nothing was checked"
  missing=1
done
[ "${missing}" -eq 0 ] || arch_done

if ! code="$(arch_read_production_code)"; then code=""; fi

# file_lines <path>: the non-comment lines of one production file, without the path and line prefix.
file_lines() { awk -v p="./$1:" 'index($0, p) == 1' <<<"${code}" | sed -E 's/^[^:]*:[0-9]+://; s#[[:space:]]+//[^"]*$##'; }

# body_of <path> <method>: every declaration of the method, from its signature to the closing brace at its indent.
body_of() {
  file_lines "$1" | awk -v decl="^ +([][A-Za-z0-9_<>,?.@]+ +)+$2[(]" '
    !on && $0 ~ decl && $0 !~ /^ +(return|new|else|throw) / && $0 !~ /;[[:space:]]*$/ {
      on = 1; match($0, /^ +/); end = substr($0, 1, RLENGTH) "}"
      print; if ($0 ~ /[}][[:space:]]*$/) on = 0; next
    }
    on { print; if ($0 == end) on = 0 }'
}

# join_lines: stdin as one line with single spaces.
join_lines() { tr '\n' ' ' | sed -E 's/[[:space:]]+/ /g; s/ \./\./g; s/\( /(/g'; }

# flat <path> <method>: the method on one line, string literals emptied.
flat() { body_of "$1" "$2" | sed -E 's/"(\\.|[^"\\])*"/""/g' | join_lines; }

# has <regex> <text>
has() { grep -qE -- "$1" <<<"$2"; }

# statements <text>: one statement or block opening per line.
statements() { sed -E 's/[;{}]/\n/g' <<<"$1"; }

# need <case> <path> <method>: sets BODY to the flat method, or fails the case and returns 1.
BODY=""
need() {
  BODY="$(flat "$2" "$3")"
  [ -n "${BODY}" ] && return 0
  arch_fail "$1" "$2 has no method $3, so nothing can be checked"
  return 1
}

# must <case> <regex> <message>: the BODY matches the regex.
must() { has "$2" "${BODY}" || arch_fail "$1" "$3"; }

# must_in <case> <path> <method> <regex> <message>
must_in() { need "$1" "$2" "$3" && must "$1" "$4" "$5"; }

# guarded <call-regex> <text>: the boolean call decides whether to go on, in a condition or through a variable.
guarded() {
  local var
  has "if \(!([A-Za-z_]+\.)*$1|\|\| !([A-Za-z_]+\.)*$1" "$2" && return 0
  has "if \(([A-Za-z_]+\.)*$1[^;{]*\{? *return|if \(([A-Za-z_]+\.)*$1[^;{]*\{[^}]*\} *else" "$2" && return 0
  var="$(sed -nE "s/.*[^A-Za-z_]([a-z][A-Za-z0-9_]*) = ([A-Za-z_]+\.)*$1.*/\1/p" <<<"$2")"
  [ -n "${var}" ] && has "if \(!${var}[^A-Za-z0-9_]|if \(${var}\) *\{? *return" "$2"
}

# tainted <text> <seed-regex>: the variables assigned, directly or in steps, from an expression matching the seed.
tainted() {
  statements "$1" | seed="$2" awk '
    BEGIN { seed = ENVIRON["seed"] }
    match($0, /[A-Za-z_][A-Za-z0-9_]* = /) {
      name = substr($0, RSTART, RLENGTH - 3); rhs = substr($0, RSTART + RLENGTH)
      hit = rhs ~ seed
      for (v in t) if (rhs ~ ("(^|[^A-Za-z0-9_.])" v "($|[^A-Za-z0-9_])")) hit = 1
      if (hit) { t[name] = 1; printf "%s|", name }
    }' | sed 's/|$//'
}

# stored-results-are-read/unposted-tooler-result-taken-as-read
# The condition under which noteUnread records is reduced to five facts: K kept for the crew, S stored,
# P posted whole, R read by a workspace tool, E an error. Any other word in it is something else deciding.
unposted="unposted-tooler-result-taken-as-read"

# recording <body>: the condition under which the body reaches unread.add; exit 1 on any other statement.
recording() {
  awk '
    function trim(s) { gsub(/^ +| +$/, "", s); return s }
    function close_of(s, o,    i, c, d, open, shut) {
      open = substr(s, o, 1); shut = open == "(" ? ")" : "}"
      for (i = o; i <= length(s); i++) {
        c = substr(s, i, 1)
        if (c == open) d++
        else if (c == shut && --d == 0) return i
      }
      return length(s)
    }
    function walk(s, under,    cond, o, c, inner) {
      for (s = trim(s); s != ""; s = trim(s)) {
        if (match(s, /^if *\(/)) {
          o = RLENGTH; c = close_of(s, o); cond = "(" substr(s, o + 1, c - o - 1) ")"
          s = trim(substr(s, c + 1))
          if (substr(s, 1, 1) == "{") { c = close_of(s, 1); inner = substr(s, 2, c - 2) }
          else { c = index(s, ";"); inner = substr(s, 1, c) }
          s = substr(s, c + 1)
          if (trim(inner) == "return;") left = left " && !" cond
          else walk(inner, under " && " cond)
        } else if (match(s, /^(final )?(boolean|var) [A-Za-z0-9_]+ = [^;]*;/)) {
          inner = substr(s, 1, RLENGTH - 1); s = substr(s, RLENGTH + 1)
          sub(/^(final )?(boolean|var) /, "", inner); o = index(inner, " = ")
          print "alias\t" substr(inner, 1, o - 1) "\t" substr(inner, o + 3)
        } else if (match(s, /^[A-Za-z0-9_]+\.unread\.add\(/)) {
          c = close_of(s, RLENGTH); s = trim(substr(s, c + 1)); sub(/^;/, "", s)
          added = added " || (1" left under ")"
        } else { bad = 1; return }
      }
    }
    {
      o = index($0, "{"); s = trim(substr($0, o + 1)); sub(/[}]$/, "", s)
      walk(s, "")
      if (bad || added == "") exit 1
      print "when\t0" added
    }' <<<"$1"
}

# inlined <expression>: each call of a ChatService method that is one return statement, replaced by what it
# returns. isGatherErrorResult is one of the facts and stays.
inlined() {
  local expr="$1" call name args body params i arg
  for _ in 1 2 3 4; do
    call="$(grep -oE '(^|[^.A-Za-z0-9_])is[A-Z][A-Za-z0-9_]*\([^()]*\)' <<<"${expr}" | grep -v 'isGatherErrorResult(' | head -1 | sed -E 's/^[^i]*//')"
    [ -n "${call}" ] || break
    name="${call%%(*}"
    body="$(flat "${chat}" "${name}")"
    params="$(sed -E 's/^[^(]*\(([^)]*)\).*/\1/; s/[^,]* ([A-Za-z0-9_]+)/\1/g; s/,/ /g' <<<"${body}")"
    body="$(sed -nE 's/^[^{]*\{ return ([^;]*); *\} *$/\1/p' <<<"${body}")"
    [ -n "${body}" ] || break
    args="${call#*(}"; args="${args%)}"
    i=1
    for arg in ${params}; do
      body="$(sed -E "s/\b${arg}\b/@${i}@/g" <<<"${body}")"; i=$((i + 1))
    done
    i=1
    while IFS= read -r arg; do
      body="${body//@${i}@/${arg}}"; i=$((i + 1))
    done <<<"$(tr ',' '\n' <<<"${args}" | sed -E 's/^ +| +$//g')"
    expr="${expr%%"${call}"*}(${body})${expr#*"${call}"}"
  done
  printf '%s' "${expr}"
}

# param_for <value>: the noteUnread parameter that the call in executeToolCall gives that value.
param_for() {
  local at
  at="$(tr ',' '\n' <<<"${given}" | sed -E 's/^ +| +$//g' | grep -nxF -- "$1" | head -1 | cut -d: -f1)"
  [ -n "${at}" ] && tr ',' '\n' <<<"${declared}" | sed -n "${at}p" | grep -oE '[A-Za-z0-9_]+ *$' | tr -d ' '
}

check_call() {
  local before opens shuts from arg
  if ! has 'noteUnread\(' "${BODY}"; then
    arch_fail "${unposted}" "${chat}: executeToolCall does not call noteUnread"; return 1
  fi
  before="${BODY%%noteUnread(*}"
  opens="${before//[^\{]/}"; shuts="${before//[^\}]/}"
  if [ $((${#opens} - ${#shuts})) -ne 1 ] || ! has '[;{}] *$' "${before}" || has '(^|[^A-Za-z0-9_])return[ ;]' "${before}"; then
    arch_fail "${unposted}" "${chat}: executeToolCall does not call noteUnread for every result"
  fi
  given="$(sed -nE 's/.*noteUnread\(([^;]*)\);.*/\1/p' <<<"${BODY}")"
  from="$(tainted "${BODY}" 'admit\(|replaced\(\)')"
  while IFS= read -r arg; do
    if ! has '^ *[A-Za-z_][A-Za-z0-9_.]*(\(\))? *$' "${arg}" || has "^ *(${from:-NONE}) *$" "${arg}"; then
      arch_fail "${unposted}" "${chat}: executeToolCall gives noteUnread a value that depends on something else: ${arg}"
    fi
  done <<<"$(tr ',' '\n' <<<"${given}")"
  has 'toolerRawOutput = ' "${BODY}" && arch_fail "${unposted}" "${chat}: executeToolCall changes toolerRawOutput"
  return 0
}

check_recording() {
  local state tool kept key raw parsed expr kind name value escaped
  # one tooler result, stored, not posted, not a reading, not an error: it must be recorded
  state="$(param_for state)"; tool="$(param_for 'toolRequest.name()')"; kept="$(param_for toolerRawOutput)"
  key="$(param_for artifactKey)"; raw="$(param_for raw)"
  if [ -z "${state}" ] || [ -z "${tool}" ] || [ -z "${kept}" ] || [ -z "${key}" ] || [ -z "${raw}" ]; then
    arch_fail "${unposted}" "${chat}: executeToolCall does not give noteUnread its toolerRawOutput, key, tool name and result"; return
  fi
  if ! parsed="$(recording "${BODY}")"; then
    arch_fail "${unposted}" "${chat}: noteUnread does something besides recording an unread result"; return
  fi
  expr="$(awk -F'\t' '$1 == "when" { print $2 }' <<<"${parsed}")"
  while IFS=$'\t' read -r kind name value; do
    [ "${kind}" = alias ] || continue
    escaped="${value//&/"\&"}"
    expr="$(sed -E "s/\b${name}\b/(${escaped})/g" <<<"${expr}")"
  done <<<"$(grep '^alias' <<<"${parsed}" | tac)"
  expr="$(inlined "${expr}")"
  expr="$(sed -E "s/${state}\.ledger\.posted\(${key}\)/P/g; s/WorkspaceTools\.readsData\(${tool}\)/R/g;
    s/isGatherErrorResult\(${raw}\)/E/g; s/\b${key} != null/S/g; s/\b${key} == null/!S/g; s/\b${kept}\b/K/g" <<<"${expr}")"
  if ! has '^[01KSPRE!&|() ]+$' "${expr}"; then
    arch_fail "${unposted}" "${chat}: noteUnread decides by something else: ${expr}"
  elif [ $(($(sed 's/[KS]/1/g; s/[PRE]/0/g' <<<"${expr}"))) -ne 1 ]; then
    arch_fail "${unposted}" "${chat}: noteUnread leaves out a tooler's stored result that was not posted"
  fi
}

given="" declared=""
if need "${unposted}" "${chat}" executeToolCall && check_call && need "${unposted}" "${chat}" noteUnread; then
  declared="$(sed -E 's/^[^(]*\(([^)]*)\).*/\1/' <<<"${BODY}")"
  check_recording
fi

# stored-results-are-read/settle-skips-reading
# stored-results-are-read/nothing-to-read-proceeds: allowed, settle calls advance at once when begin answers false.
calls='(^|[^.A-Za-z0-9_])advance\(|this\.advance\(|::advance([^A-Za-z]|$)'
# advance_calls: the lines on stdin that call advance, declarations left out.
advance_calls() { grep -E "${calls}" | grep -vE '^ +([A-Za-z]+ +)*void +advance\(' || true; }
allowed="$({ body_of "${orch}" settle; body_of "${orch}" heldOrAdvancedAfterReadings; } | advance_calls)"
while IFS= read -r line; do
  [ -n "${line}" ] || continue
  grep -qxF -- "${line}" <<<"${allowed}" || arch_fail settle-skips-reading "${orch}: advance is called outside settle and heldOrAdvancedAfterReadings: ${line}"
done <<<"$(file_lines "${orch}" | advance_calls)"
runs='\.advance\(\)|PhaseSettle::advance'
inside="$(body_of "${orch}" advance | grep -cE "${runs}")"
total="$(file_lines "${orch}" | grep -cE "${runs}")"
[ "${total}" -eq "${inside}" ] || arch_fail settle-skips-reading "${orch}: a method other than advance runs the advance of a PhaseSettle"
if need settle-skips-reading "${orch}" settle; then
  if ! { guarded 'begin\(' "${BODY}" && has 'begin\(.*advance\(' "${BODY}"; }; then
    arch_fail settle-skips-reading "${orch}: settle calls advance without asking ReadingRound.begin first"
  fi
fi

# stored-results-are-read/settlement-not-held
must_in settlement-not-held "${orch}" holdsForTurns 'readings\.inProgress\(\)' "${orch}: holdsForTurns leaves out readings.inProgress"
must_in settlement-not-held "${orch}" holdsPhase 'holdsForTurns\(\)' "${orch}: holdsPhase does not ask holdsForTurns"
must_in settlement-not-held "${orch}" settlePhase 'heldOrAdvancedAfterReadings\(' "${orch}: settlePhase does not ask heldOrAdvancedAfterReadings"

# stored-results-are-read/decision-without-the-model
check_reply() {
  local prompts replies
  prompts="$(tainted "${BODY}" 'ReadingDecision\.prompt\(')"
  replies="$(tainted "${BODY}" "decisionCall\([^)]*(ReadingDecision\.prompt\(|[^A-Za-z0-9_](${prompts:-NONE})[^A-Za-z0-9_])")"
  has "ReadingDecision\.tasks\((${replies:-NONE})[,.]|ReadingDecision\.tasks\([^;]*decisionCall\(" "${BODY}" ||
    arch_fail decision-without-the-model "${round}: ask does not give ReadingDecision.tasks the reply of decisionCall made on ReadingDecision.prompt"
}
need decision-without-the-model "${round}" ask && check_reply
must_in decision-without-the-model "${orch}" decisionCall 'simpleLlmCallWithTokens\(' "${orch}: decisionCall does not call the model through simpleLlmCallWithTokens"

# stored-results-are-read/code-chooses-the-results
texts='\.(equals|equalsIgnoreCase|contains|matches|matcher|startsWith|endsWith|indexOf|compareTo|toLowerCase|toUpperCase|regionMatches)\('
for f in "${decision}" "${round}"; do
  lines="$(file_lines "${f}")"
  sizes="$(sed -E 's/(Integer|Long)\.toString\([a-z][A-Za-z0-9_]*\.(bytes|count|rows)\(\)\)//g' <<<"${lines}" |
    grep -E '(^|[^A-Za-z0-9_])[a-z][A-Za-z0-9_]*\.(bytes|count|rows)\(\)|::(bytes|count|rows)([^A-Za-z]|$)' || true)"
  [ -z "${sizes}" ] || arch_fail code-chooses-the-results "${f}: the size of a group is used for more than the prompt: ${sizes}"
  aliases="$(tainted "$(join_lines <<<"${lines}")" '(userQuery|\.tool\(\))[[:space:]]*$')"
  tested="$(grep -E "(^|[^A-Za-z0-9_])(query|userQuery|toolName${aliases:+|${aliases}})([^A-Za-z0-9_]|$)|\.tool\(\)" <<<"${lines}" | grep -E "${texts}" || true)"
  [ -z "${tested}" ] || arch_fail code-chooses-the-results "${f}: the text of the question or of a tool name is tested: ${tested}"
done

# stored-results-are-read/decided-twice
if need decided-twice "${round}" begin; then
  if ! { guarded 'claim\(' "${BODY}" && has 'readings\.claim\(.*submit' "${BODY}"; }; then
    arch_fail decided-twice "${round}: begin submits the decision without taking readings.claim"
  fi
fi
must_in decided-twice "${rstate}" claim 'if \((this\.)?decided( \|\|[^{;]*)?\) *\{? *return false|if \(!(this\.)?decided\).*return true.*return false' \
  "${rstate}: claim no longer returns false for a question already decided"

# stored-results-are-read/claim-lost-on-restart
replay="$(file_lines "${reducer}" | sed -nE 's/.*READING_DECIDED, *CoordinatorStateReducer::([A-Za-z]+).*/\1/p')"
if [ -z "${replay}" ]; then
  arch_fail claim-lost-on-restart "${reducer}: no handler replays a reading decision"
else
  must_in claim-lost-on-restart "${reducer}" "${replay}" 'readings\.claim\(' "${reducer}: ${replay} replays a reading decision without readings.claim"
fi

# stored-results-are-read/failed-call-counts-as-read
if need failed-call-counts-as-read "${scope}" note; then
  must failed-call-counts-as-read 'if \([^{]*(\(|\|\| )failed( \|\||\))[^{]*\{? *return|if \([^{|]*!failed[ )]' "${scope}: note keeps the keys of a failed call"
  must failed-call-counts-as-read 'if \([^{]*(\(|\|\| )!WorkspaceTools\.readsData\([^{]*\{? *return|if \([^{|!]*WorkspaceTools\.readsData\(' \
    "${scope}: note keeps the keys of a tool that does not read stored data"
fi
check_note() {
  local told name
  told="$(sed -nE 's/.*ReadingScope\.note\(([^;]*)\);.*/\1/p' <<<"${BODY}")"
  name="$(sed -nE 's/.*, ([a-z][A-Za-z0-9_]*)$/\1/p' <<<"${told}")"
  [ -z "${name}" ] || told="$(statements "${BODY}" | grep -E "boolean ${name} = " || true)"
  if ! { has 'replaced\(\)' "${told}" && has 'isGatherErrorResult\(' "${told}" && has '\|\|' "${told}" && ! has '&&' "${told}"; }; then
    arch_fail failed-call-counts-as-read "${chat}: executeToolCall does not tell note that a replaced or an error result failed"
  fi
}
need failed-call-counts-as-read "${chat}" executeToolCall && check_note

# stored-results-are-read/reply-lists-other-keys
check_named() {
  local var puts other
  var="$(sed -nE 's/.*[^A-Za-z0-9_]([a-z][A-Za-z0-9_]*) = readingScope\.get\(\).*/\1/p' <<<"${BODY}")"
  puts="$(file_lines "${sub}" | grep -E 'put[A-Za-z]*\(.*FIELD_READ_KEYS|FIELD_READ_KEYS,' || true)"
  other="$(grep -vE "put\(ReadingRound\.FIELD_READ_KEYS, *((List|Set)\.copyOf\(|new ArrayList<>\()?${var:-NONE}\.keys\(\)\)?\);" <<<"${puts}" || true)"
  if ! { [ -n "${puts}" ] && [ -z "${other}" ]; }; then
    arch_fail reply-lists-other-keys "${sub}: the signal of a reading turn lists as read something other than the keys of its ReadingScope: ${other}"
  fi
}
need reply-lists-other-keys "${sub}" nameReading && check_named

# stored-results-are-read/reply-alone-marks-read
closes="$(file_lines "${round}" | grep -E 'readings\.close(WithoutFinding)?\(' || true)"
[ -n "${closes}" ] || arch_fail reply-alone-marks-read "${round}: no task is closed, so nothing can be checked"
empty='((List|Set)\.of\(\)|Collections\.empty(List|Set)\(\)|new (ArrayList|HashSet)<>\(\))'
value="(${empty}|(state\.)?readings\.readBy\([A-Za-z]+, *readKeys\([A-Za-z]+\)\))"
while IFS= read -r line; do
  [ -n "${line}" ] || continue
  has "readings\.close(WithoutFinding)?\([A-Za-z.()]+, *([^?]+\? *)?${value}( *: *${value})?\);" "${line}" ||
    arch_fail reply-alone-marks-read "${round}: a task is closed with keys other than readBy of the reply's readKeys: ${line}"
done <<<"${closes}"

# stored-results-are-read/unreported-read-taken-as-known
check_silent_close() {
  local silent cond body='[^}]*closeWithoutFinding\('
  silent="$(tainted "${BODY}" 'reportsNothing\(')"
  cond="(([A-Za-z_]+\.)?reportsNothing\([^()]*\)|(${silent:-NONE}))"
  has "if \(${cond}\) *\{?${body}|if \(!${cond}\) *\{[^}]*\} *else *\{?${body}|${cond} *\?[^:;]*closeWithoutFinding\(" "${BODY}" ||
    arch_fail unreported-read-taken-as-known "${round}: signalled does not close a task with closeWithoutFinding when reportsNothing says the signal gives no finding"
}
# view_calls: each UnreadResults.view call on stdin, up to its closing parenthesis, one per line.
view_calls() {
  awk '{
    s = $0
    while ((at = index(s, "UnreadResults.view(")) > 0) {
      s = substr(s, at); depth = 0
      for (i = 1; i <= length(s); i++) {
        c = substr(s, i, 1)
        if (c == "(") depth++
        if (c == ")" && --depth == 0) break
      }
      print substr(s, 1, i); s = substr(s, i + 1)
    }
  }'
}
check_silent_view() {
  local silent bare
  silent="$(tainted "${BODY}" 'silentKeys\(\)')"
  bare="$(view_calls <<<"${BODY}" | grep -vE "silentKeys\(\)|[^A-Za-z0-9_.](${silent:-NONE})[^A-Za-z0-9_]" || true)"
  [ -z "${bare}" ] || arch_fail unreported-read-taken-as-known "${orch}: storedResultsForSynthesis gives UnreadResults.view without ReadState.silentKeys: ${bare}"
}
need unreported-read-taken-as-known "${round}" signalled && check_silent_close
need unreported-read-taken-as-known "${orch}" storedResultsForSynthesis && check_silent_view

# stored-results-are-read/synthesis-not-told
check_returns() {
  local told returned
  told="$(tainted "${BODY}" 'UnreadResults\.view\(')"
  returned="$(statements "${BODY}" | grep -E '(^|[^A-Za-z0-9_])return ' | grep -vE 'return null *$' || true)"
  if ! { [ -n "${returned}" ] && ! grep -qvE "UnreadResults\.view\(|[^A-Za-z0-9_](${told:-NONE})([^A-Za-z0-9_]|$)" <<<"${returned}"; }; then
    arch_fail synthesis-not-told "${orch}: storedResultsForSynthesis returns a text without UnreadResults.view"
  fi
}
check_added() {
  local from
  from="$(tainted "${BODY}" 'storedResultsForSynthesis\(')"
  has "synthesize\([^;]*[^A-Za-z0-9_.](${from:-NONE})[^A-Za-z0-9_]" "${BODY}" ||
    arch_fail synthesis-not-told "${orch}: runSynthesis does not add what storedResultsForSynthesis returns to the discussion it synthesizes from"
}
need synthesis-not-told "${orch}" storedResultsForSynthesis && check_returns
need synthesis-not-told "${orch}" runSynthesis && check_added

# stored-results-are-read/key-without-a-stored-call
check_lookup() {
  local v
  v="$(sed -nE 's/.*[^A-Za-z0-9_]([a-z][A-Za-z0-9_]*) = held\.get\(key\).*/\1/p' <<<"${BODY}")"
  v="${v:-NONE}"
  if ! { has "if \(${v} == null\) \{([^}]|\{\})*\} else|if \(${v} == null\) *\{?([^}]|\{\})*continue;|if \(${v} != null\) \{" "${BODY}" &&
    ! has "if \(${v} == null\) \{[^}]*(keys|readings)\." "${BODY}"; }; then
    arch_fail key-without-a-stored-call "${unread}: groups no longer drops a key that no stored call holds"
  fi
}
need key-without-a-stored-call "${unread}" groups && check_lookup

# stored-results-are-read/another-agents-key
must_in another-agents-key "${unread}" entry 'ownKey\(' "${unread}: entry no longer asks ownKey"

# stored-results-are-read/task-outside-the-unread
if need task-outside-the-unread "${decision}" tasks; then
  must task-outside-the-unread 'if \(([^{]*&& )?[A-Za-z]+\.contains\(reader\)( &&[^{|]*)?\)? .*new ReadingTask\(' "${decision}: a task is kept for a reader that is not eligible"
  must task-outside-the-unread 'keys\([^;]*, *allowed\)' "${decision}: the keys of a task are not limited to the unread ones"
  widened="$(statements "${BODY}" | grep -E 'allowed\.add(All)?\(' | grep -vE '\.(pattern|keys)\(\)\)' || true)"
  [ -z "${widened}" ] || arch_fail task-outside-the-unread "${decision}: something other than an unread group's keys and pattern is allowed: ${widened}"
fi
if need task-outside-the-unread "${decision}" keys; then
  must task-outside-the-unread '\.filter\([^;]*allowed\.contains\(' "${decision}: keys does not filter by the unread keys"
  has '\|\| *allowed\.contains|allowed\.contains\([a-z]+\) *\|\|' "${BODY}" && arch_fail task-outside-the-unread "${decision}: the unread filter has a way around it"
fi

# stored-results-are-read/reader-without-read-tools
if need reader-without-read-tools "${round}" readers; then
  must reader-without-read-tools '(filter\(|if \()[^;{]*\.path\(RESUME_READS\)\.asBoolean\((false)?\).*readers\.put' "${round}: readers takes an agent without asking for readsWorkspace"
fi
consts="$(file_lines "${round}")"
has 'RESUME_READS = "readsWorkspace"' "${consts}" || arch_fail reader-without-read-tools "${round}: RESUME_READS is not readsWorkspace"

# stored-results-are-read/reading-turn-unbound
must_in reading-turn-unbound "${sub}" readAndRespond 'try \([^{]*ReadingScope\.bind\(\).*runTurn\(' "${sub}: readAndRespond runs the turn without binding a ReadingScope"

# stored-results-are-read/reading-turn-offers-other-tools
if need reading-turn-offers-other-tools "${chat}" loopSpecs; then
  must reading-turn-offers-other-tools 'turnSpecs\(\)' "${chat}: loopSpecs does not build its list from turnSpecs"
  has 'tools\(\)\.specs\(\)' "${BODY}" && arch_fail reading-turn-offers-other-tools "${chat}: loopSpecs reads the unfiltered tool list"
fi
must_in reading-turn-offers-other-tools "${chat}" turnSpecs 'filter\([^;]*offeredThisTurn\(' "${chat}: turnSpecs does not filter by offeredThisTurn"
must_in reading-turn-offers-other-tools "${chat}" offeredThisTurn 'return !ReadingScope\.active\(\) \|\| WorkspaceTools\.isWorkspace\([A-Za-z]+\);' \
  "${chat}: offeredThisTurn does not ask both ReadingScope.active and WorkspaceTools.isWorkspace"

# stored-results-are-read/reading-turn-runs-other-tools
must_in reading-turn-runs-other-tools "${chat}" findExecutor 'if \(!offeredThisTurn\([A-Za-z]+\)\) *\{? *return null.*getValue\(\)|if \(offeredThisTurn\(.*getValue\(\)' \
  "${chat}: findExecutor hands out an executor without asking offeredThisTurn"

# stored-results-are-read/reading-turn-gets-a-stand-in
must_in reading-turn-gets-a-stand-in "${chat}" contributesRawOutput '&& !ReadingScope\.active\(\)|!ReadingScope\.active\(\) &&' "${chat}: contributesRawOutput does not ask ReadingScope.active"
if need reading-turn-gets-a-stand-in "${chat}" directChat; then
  must reading-turn-gets-a-stand-in 'contributesRawOutput\(\)' "${chat}: directChat does not take its raw output setting from contributesRawOutput"
  other="$(statements "${BODY}" | grep -E 'toolerRawOutput = |discuss\(\)' | grep -vE 'toolerRawOutput = contributesRawOutput\(\) *$' || true)"
  [ -z "${other}" ] || arch_fail reading-turn-gets-a-stand-in "${chat}: directChat sets raw output another way: ${other}"
fi

# stored-results-are-read/readings-share-a-conversation
check_conversation_name() {
  local task
  task="$(tainted "${BODY}" 'readingTask\.get\(\)')"
  task="(readingTask\.get\(\)|${task:-NONE})"
  has "(^|[^A-Za-z0-9_.])threadId *(\+|\.concat\()[^;]*[^A-Za-z0-9_.]${task}([^A-Za-z0-9_]|$)" "${BODY}" ||
    arch_fail readings-share-a-conversation "${sub}: conversationFor does not add the turn's reading task to the thread id"
}
check_request_name() {
  local named requests other
  named="$(tainted "${BODY}" 'conversationFor\(')"
  requests="$(grep -oE 'new (ChatService\.)?ChatRequest\( ?[^,;]*' <<<"${BODY}" || true)"
  other="$(grep -vE "ChatRequest\( ?(conversationFor\(|(${named:-NONE})$)" <<<"${requests}" || true)"
  if ! { [ -n "${requests}" ] && [ -z "${other}" ]; }; then
    arch_fail readings-share-a-conversation "${sub}: runMullingInference does not name the conversation of its request with conversationFor: ${other}"
  fi
}
# The call counts only while the reading task is set: after readingTask.set and before readingTask.remove.
check_conversation_cleared() {
  local named window
  window="${BODY%%readingTask.remove(*}"
  window="${window#*readingTask.set(}"
  named="$(tainted "${window}" 'conversationFor\(')"
  has "clearConversation\( ?(conversationFor\(|(${named:-NONE})\))" "${window}" ||
    arch_fail readings-share-a-conversation "${sub}: readAndRespond does not call clearConversation on what conversationFor gives while the reading task is still set"
}
need readings-share-a-conversation "${sub}" conversationFor && check_conversation_name
need readings-share-a-conversation "${sub}" runMullingInference && check_request_name
need readings-share-a-conversation "${sub}" readAndRespond && check_conversation_cleared

# stored-results-are-read/allowance-shared
check_own_allowance() {
  local declared other
  declared="$(statements "${BODY}" | grep -E '(^|[^A-Za-z0-9_.])(ToolLoopState|var) [a-z][A-Za-z0-9_]* = ' || true)"
  other="$(grep -E 'ToolLoopState ' <<<"${declared}" | grep -vE '= new ToolLoopState\(' || true)"
  if ! { has '= new ToolLoopState\(' "${declared}" && [ -z "${other}" ]; }; then
    arch_fail allowance-shared "${chat}: callWithToolLoop does not build a new ToolLoopState for its own call: ${other}"
  fi
}
need allowance-shared "${chat}" callWithToolLoop && check_own_allowance
# A field is a declaration at the class's member indent; a method has a parenthesis before any = or ;.
fields="$(file_lines "${chat}" | sed -E 's/@[A-Za-z0-9_.]+(\([^()]*\))?[[:space:]]?//g' |
  grep -E '^    [^ (=;][^(=;]*[^A-Za-z0-9_]ToolLoopState[^A-Za-z0-9_(=;][^(=;]*[=;]' | grep -vE '^ +(return|import) ' || true)"
[ -z "${fields}" ] || arch_fail allowance-shared "${chat}: ChatService keeps a ToolLoopState in a field: ${fields}"

# stored-results-are-read/waits-by-the-clock
# stored-results-are-read/deadline-is-a-safety-net: allowed, coordinator.openTurnDeadline gives the reader's deadline; none of the patterns names it.
clock='sleep\(|\.wait\(|await[A-Za-z]*\(|\.poll\(|orTimeout|completeOnTimeout|[Ss]chedule[A-Za-z]*\(|@Scheduled|TimeUnit|Duration|Instant\.|currentTimeMillis|nanoTime|LocalDateTime|Clock|TIMEOUT|Timeout|_(SECONDS|MILLIS|MS|MINUTES)([^A-Za-z]|$)|\.get\([^()]*,[^()]*SECONDS'
for f in "${round}" "${rstate}" "${decision}" "${order}"; do
  hit="$(file_lines "${f}" | sed -E 's/"(\\.|[^"\\])*"/""/g' | grep -E "${clock}" || true)"
  [ -z "${hit}" ] || arch_fail waits-by-the-clock "${f}: a reading waits by time: ${hit}"
done

# stored-results-are-read/unread-line-reaches-the-asker
must_in unread-line-reaches-the-asker "${manifest}" answer 'removeOutside\(UnreadResults\.line\(\), *cleaned\)' "${manifest}: answer no longer removes UnreadResults.line"

# stored-results-are-read/task-line-reaches-the-asker
must_in task-line-reaches-the-asker "${manifest}" answer 'removeOutside\(ReadingDecision\.MARKER_LINE, *cleaned\)' "${manifest}: answer no longer removes ReadingDecision.MARKER_LINE"
task="$(awk '/^<!-- section: / { on = ($0 == "<!-- section: task -->"); next } on && NF' "${words}")"
if [ -z "${task}" ]; then
  arch_fail task-line-reaches-the-asker "${words}: there is no task section"
elif grep -qvE '^\[READING\]' <<<"${task}"; then
  arch_fail task-line-reaches-the-asker "${words}: a line of the task section does not open with the READING marker"
fi

# stored-results-are-read/ceiling-answer-silent
if need ceiling-answer-silent "${orch}" ceilingAnswer; then
  must ceiling-answer-silent '\+ *notReadNotice\(|notReadNotice\([a-z]*\) *\+' "${orch}: ceilingAnswer does not add notReadNotice"
  bare="$(statements "${BODY}" | grep -E 'return .*buildFallbackResponse\(' | grep -v 'notReadNotice(' || true)"
  [ -z "${bare}" ] || arch_fail ceiling-answer-silent "${orch}: ceilingAnswer returns the fallback findings without notReadNotice"
fi

# stored-results-are-read/reading-words-in-code
literals="$(file_lines "${decision}" | join_lines | sed -E 's/" ?\+ ?"//g' | grep -oE '"(\\.|[^"\\])*"' || true)"
prose="$(awk '{ n = 0; for (i = 1; i <= NF; i++) if ($i ~ /[A-Za-z]/) n++; if (n >= 4) print }' <<<"${literals}")"
[ -z "${prose}" ] || arch_fail reading-words-in-code "${decision}: words are written in Java: ${prose}"
# renders <method> <section>: the method renders that section of reading.md.
renders() {
  local text
  text="$(body_of "${decision}" "$1" | join_lines)"
  has "PromptFiles\.render\(FILE, \"$2\"" "${text}" || arch_fail reading-words-in-code "${decision}: $1 does not render the $2 section of reading.md"
}
renders prompt decide
renders taskText task
consts="$(file_lines "${decision}")"
has 'FILE = "reading\.md"' "${consts}" || arch_fail reading-words-in-code "${decision}: FILE is not reading.md"

# stored-results-are-read/proving-tests-kept
# A method of that name in a test source; its annotations are not judged.
for t in aReaderIsAskedTheSettlementWaitsAndWhatItReadIsNoLongerNotRead \
  aReplyWithoutASuccessfulReadLeavesTheGroupNotRead aThreadGetsOneReadingDecision \
  aCrewWithNoReaderHasNoReadingRound withNothingUnreadThereIsNoDecision \
  theHardCeilingAnswersAndSaysWhatWasNotRead \
  aReadingTurnOffersTheWorkspaceToolsAloneAndRefusesAnyOtherAsUnknown \
  aReadingTurnIsAskedForLessAndLeavesNothingUnread theKeysOfSuccessfulWorkspaceReadsAreNoted \
  malformedOverlongAndForgedEntriesAreDropped aKeyTheStoreDoesNotHoldAndAResultShownWholeAreLeftOut \
  aCopiedTaskLineIsRemovedFromAnAnswer whatAFailedReaderReadIsNotCalledUnreadNorKnown \
  aReaderThatStandsAsideReportedNothingFromWhatItRead whatAReaderReportedAtItsTurnLimitCountsAsRead \
  whatAReaderOpenedWithoutReportingIsNotReadUnlessAnotherReportsIt aCutOffDecisionIsNeverReadAsNoTasks \
  aDecisionThatOpensWithProseIsStillTaken theDecisionCallsTokensCountAmongTheSelectionTokens \
  theTaskSaysWhatIsStoredUnderEachKeySoNoCallIsNeededToFindOut \
  storedArgumentsAndToolNamesCannotForgeAMarkerOrEndALine \
  anAgentAtItsTurnLimitIsAskedOnceForWhatItFoundAndOffersNoMoreTools \
  anAgentThatStillAsksForToolsAtTheClosingCallMadeNoReport theClosingCallLeavesTheAgentsToolFiguresAsTheyWere \
  aTurnWhoseDiscussionEndedMakesNoFurtherModelOrToolCall \
  aDiscussionThatEndsWhileTheModelAnswersRunsNoneOfItsToolCalls \
  theThreadsEndReachesTheLoopThroughTheDiscussionCall aTurnWhoseThreadWasStoppedPublishesNoSignal \
  threeTasksRunAtOnceAndTheFourthStartsWhenOneEnds \
  eachTurnHasItsOwnConversationItsOwnReadsAndItsOwnAllowance \
  aToolersResultItSawWholeButDidNotPostIsUnread aToolersAgreeOverAnUnpostedResultGetsTheReadingRoundAsked; do
  decls="$(grep -rhE "^[[:space:]]*(@[A-Za-z0-9_.]+(\([^()]*\))?[[:space:]]*)*([][A-Za-z0-9_<>.]+[[:space:]]+)+${t}\(" agent-runtime/src/test --include='*.java' 2>/dev/null |
    grep -cvE '^[[:space:]]*(return|new|else|throw) ' || true)"
  [ "${decls}" -gt 0 ] || arch_fail proving-tests-kept "the test ${t} is gone"
done
arch_done
