#!/usr/bin/env bash
# Rule: second-brief-is-carried-out
# ADL: NEVER [second-brief-is-carried-out] the coordinator gathers again on its own judgment, more than once for a question, or briefs an agent before the log holds what it asked
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: arch_read_production_code and awk over the Java sources, comments and string contents blanked; grep judges the text.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init second-brief-is-carried-out "${1:-}"

nats=agent-runtime/src/main/java/ai/kubemoot/agent/nats
brief="${nats}/SecondBrief.java"
state="${nats}/SecondBriefState.java"
reducer="${nats}/CoordinatorStateReducer.java"
orch="${nats}/DiscussionOrchestrator.java"
paths=("${brief}" "${state}" "${reducer}" "${orch}")

# code <file>...: the Java sources without comments, string and character contents emptied.
code() {
  awk '
    { out = ""; n = length($0)
      for (i = 1; i <= n; i++) {
        c = substr($0, i, 1); two = substr($0, i, 2)
        if (block) { if (two == "*/") { block = 0; i++ } }
        else if (quote != "") { if (c == "\\") i++; else if (c == quote) { out = out c; quote = "" } }
        else if (two == "/*") { block = 1; i++ }
        else if (two == "//") break
        else { out = out c; if (c == "\"" || c == "\047") quote = c }
      }
      quote = ""; print out }' "$@"
}
# flat: stdin as one line with single spaces.
flat() { tr '\n' ' ' | tr -s '[:space:]' ' '; }
# methods <file> <name> <mode>: the methods of that name declared at the class's first level (mode keep), or the file without them (mode drop).
methods() {
  code "$1" | awk -v head="^    ([A-Za-z<].*[ >])?$2[(]" -v keep="$3" '
    !inside && $0 ~ head { inside = 1; depth = 0; opened = 0 }
    { if ((inside && keep == "keep") || (!inside && keep == "drop")) print }
    inside { o = gsub(/[{]/, "{"); c = gsub(/[}]/, "}"); depth += o - c; if (o) opened = 1
             if (opened && depth <= 0) inside = 0 }'
}

# shellcheck disable=SC2016 # an awk program, not a shell expansion
java_awk='
  # close_of: the position of the bracket that closes the one at position from.
  function close_of(s, from, open, shut,    i, c, d) {
    for (i = from; i <= length(s); i++) {
      c = substr(s, i, 1)
      if (c == open) d++
      else if (c == shut && --d == 0) return i
    }
    return length(s)
  }
  # end_of: the last position of the block or single statement that starts at from.
  function end_of(s, from) {
    while (substr(s, from, 1) == " ") from++
    if (substr(s, from, 1) == "{") return close_of(s, from, "{", "}")
    return from + index(substr(s, from), ";") - 1
  }
  # parts: the top-level operands of a condition joined by the doubled operator op, spaces removed.
  function parts(cond, op, out,    i, c, d, n, cur) {
    gsub(/ /, "", cond); n = 0; cur = ""
    for (i = 1; i <= length(cond); i++) {
      c = substr(cond, i, 1)
      if (c == "(") d++
      if (c == ")") d--
      if (d == 0 && substr(cond, i, 2) == op op) { out[++n] = cur; cur = ""; i++ }
      else cur = cur c
    }
    out[++n] = cur
    return n
  }
  # next_if: finds the next if at or after position at; sets COND and BODY (where its statement starts).
  function next_if(s, at,    rest, open, shut) {
    rest = substr(s, at)
    if (!match(rest, /(^|[^A-Za-z0-9_])if *[(]/)) return 0
    open = at + RSTART + RLENGTH - 2
    shut = close_of(s, open, "(", ")")
    COND = substr(s, open + 1, shut - open - 1)
    BODY = shut + 1
    return open
  }
'

# guarded <method text> <operand regex> <stop regex> <return regex>: before the first stop, an if at the method's own level
# has the operand as one side of its || condition and returns.
guarded() {
  S="$1" ATOM="$2" STOP="$3" RET="$4" awk "${java_awk}"'
    BEGIN {
      s = ENVIRON["S"]; stop = match(s, ENVIRON["STOP"]) ? RSTART : length(s) + 1
      for (at = 1; (open = next_if(s, at)) && open < stop; at = open + 1) {
        head = substr(s, 1, open); level = gsub(/[{]/, "", head) - gsub(/[}]/, "", head)
        if (level != 1 || substr(s, BODY, end_of(s, BODY) - BODY + 1) !~ ENVIRON["RET"]) continue
        n = parts(COND, "|", p)
        for (i = 1; i <= n; i++) if (p[i] ~ ("^(" ENVIRON["ATOM"] ")$")) exit 0
      }
      exit 1
    }'
}

# unlogged <carryOut text>: the text without the blocks that run only when enterSecondGathering returned true.
unlogged() {
  S="$1" awk "${java_awk}"'
    function is_call(x) { return x ~ /^([A-Za-z_][A-Za-z0-9_]*[.])*enterSecondGathering[(].*[)](==true)?$/ || (var != "" && x == var) }
    function holds(cond,    n, i, p, q) {
      if (parts(cond, "|", q) > 1) return 0
      n = parts(cond, "&", p)
      for (i = 1; i <= n; i++) if (is_call(p[i])) return 1
      return 0
    }
    function negated(cond) { gsub(/ /, "", cond); return substr(cond, 1, 1) == "!" && is_call(substr(cond, 2)) }
    function blank(from, to) { s = substr(s, 1, from - 1) sprintf("%*s", to - from + 1, "") substr(s, to + 1) }
    BEGIN {
      s = ENVIRON["S"]
      if (match(s, /boolean [A-Za-z0-9_]+ = [A-Za-z0-9_.]*enterSecondGathering[(]/)) {
        var = substr(s, RSTART + 8, RLENGTH - 8); sub(/ .*/, "", var)
      }
      for (at = 1; (open = next_if(s, at)); at = open + 1) {
        last = end_of(s, BODY)
        if (holds(COND)) blank(BODY, last)
        else if (negated(COND) && match(substr(s, last + 1), /^ *else /)) {
          from = last + RLENGTH + 1; blank(from, end_of(s, from))
        }
      }
      print s
    }'
}

# second-brief-is-carried-out/not-the-models-call: only carryOut of SecondBrief calls enterSecondGathering; its declaration is no call.
not_the_models_call() {
  local hits file text
  hits="$(arch_read_production_code 'enterSecondGathering')" || hits=""
  while IFS= read -r file; do
    [[ "${file}" == *.java ]] || continue
    file="${file#./}"
    if [ "${file}" = "${brief}" ]; then
      text="$(methods "${file}" carryOut drop | flat)"
    elif [ "${file}" = "${orch}" ]; then
      text="$(code "${file}" | sed -E 's/^    ([a-z]+ )*boolean enterSecondGathering\(/    declared(/' | flat)"
    else
      text="$(code "${file}" | flat)"
    fi
    if grep -qE '(^|[^A-Za-z0-9_])enterSecondGathering *\(|:: *enterSecondGathering' <<<"${text}"; then
      arch_fail not-the-models-call "${file} calls enterSecondGathering outside carryOut of SecondBrief"
    fi
  done <<<"$(cut -d: -f1 <<<"${hits}" | sort -u)"
}

# second-brief-is-carried-out/unbounded: claim refuses a taken brief; offer returns no tool when disabled or taken.
unbounded() {
  local claim offer pair
  claim="$(methods "${state}" claim keep | flat)"
  guarded "${claim}" '(this[.])?taken[(][)]' '(^|[^A-Za-z0-9_])asks =' 'return false *;' ||
    arch_fail unbounded "${state}: claim does not refuse when taken() holds"
  offer="$(methods "${brief}" offer keep | flat)"
  for pair in '!(this[.])?enabled[(][)];enabled() does not hold' '[A-Za-z0-9_]+[.]secondBrief[.]taken[(][)];the second brief is taken'; do
    guarded "${offer}" "${pair%;*}" 'new SecondBriefTool' 'return Optional[.]empty[(][)] *;' ||
      arch_fail unbounded "${brief}: offer can return a tool when ${pair#*;}"
  done
}

# second-brief-is-carried-out/sent-before-logged: every publish of carryOut runs only after enterSecondGathering returned true.
sent_before_logged() {
  local body
  body="$(methods "${brief}" carryOut keep | flat)"
  [ -n "${body}" ] || { arch_fail sent-before-logged "${brief} has no method carryOut, so its publishing cannot be checked"; return; }
  if grep -qE '(^|[^A-Za-z0-9_])publish(Directed)? *\(|:: *publish(Directed)?([^A-Za-z0-9_]|$)' <<<"$(unlogged "${body}")"; then
    arch_fail sent-before-logged "${brief}: carryOut publishes outside the block that runs only when enterSecondGathering returned true"
  fi
}

# second-brief-is-carried-out/bound-not-replayed: the reducer handles BRIEFED_AGAIN and the handler claims the thread's second brief.
bound_not_replayed() {
  local entry handler body
  entry="$(code "${reducer}" | flat | grep -oE '(entry|put) ?\( ?(CoordinatorEvent\.)?BRIEFED_AGAIN ?,[^;]*' | head -n 1)"
  [ -n "${entry}" ] || { arch_fail bound-not-replayed "${reducer} registers no handler for BRIEFED_AGAIN"; return; }
  handler="$(sed -nE 's/^[^,]*, ?CoordinatorStateReducer ?:: ?([A-Za-z0-9_]+).*/\1/p' <<<"${entry}")"
  if [ -n "${handler}" ]; then
    body="$(methods "${reducer}" "${handler}" keep | flat)"
  else
    body="${entry}"
  fi
  grep -qE '\.secondBrief\.claim *\(' <<<"${body}" ||
    arch_fail bound-not-replayed "${reducer}: the handler of BRIEFED_AGAIN does not call claim on the thread's secondBrief"
}

# second-brief-is-carried-out/proving-tests-kept: a method of each name stands in the test sources of agent-runtime.
proving_tests_kept() {
  local tests=agent-runtime/src/test/java sources="" t
  local -a files=()
  [ ! -d "${tests}" ] || mapfile -t files < <(find "${tests}" -type f -name '*.java' | sort)
  [ "${#files[@]}" -eq 0 ] || sources="$(code "${files[@]}" | flat)"
  for t in aCallOfTheToolGathersAgainAndTheSecondSynthesisCarriesNoTool \
    aRestartedCoordinatorSendsTheBriefAgainAndOffersNoSecondOne withoutTheSettingNoToolIsOffered \
    analystsAndUnknownNamesAreRefusedInsideTheCallAndNothingIsSpent; do
    grep -qE "void ${t} *\(" <<<"${sources}" || arch_fail proving-tests-kept "the test ${t} is gone from ${tests}"
  done
}

# second-brief-is-carried-out/nothing-read: with a file of PATHS missing, no other case is judged.
for p in "${paths[@]}"; do
  [ -f "${p}" ] || arch_fail nothing-read "${p} is missing, so nothing can be checked"
done
if [ "${FAILURES}" -eq 0 ]; then
  not_the_models_call
  unbounded
  sent_before_logged
  bound_not_replayed
  proving_tests_kept
fi
arch_done
