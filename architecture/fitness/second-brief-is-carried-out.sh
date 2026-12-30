#!/usr/bin/env bash
# Rule: second-brief-is-carried-out
# ADL: NEVER [second-brief-is-carried-out] the coordinator gathers again on its own judgment, more than once for a question, or briefs an agent before the log holds what it asked
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: the production-code reader and awk, which reads the Java methods of the PATHS files and the test sources without comments and strings.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init second-brief-is-carried-out "${1:-}"

nats=agent-runtime/src/main/java/ai/kubemoot/agent/nats
brief="${nats}/SecondBrief.java"
brief_state="${nats}/SecondBriefState.java"
reducer="${nats}/CoordinatorStateReducer.java"
orch="${nats}/DiscussionOrchestrator.java"
paths=("${brief}" "${brief_state}" "${reducer}" "${orch}")

# clean <file>...: the Java sources without comments and without the contents of literals; line numbers are kept.
clean() {
  awk '
    function skip_block(   e) { e = index(substr($0, i), "*/"); if (!e) { i = n + 1; return } i += e + 1; comment = 0 }
    function skip_text(   e) { e = index(substr($0, i), "\"\"\""); if (!e) { i = n + 1; return } i += e + 2; text = 0; out = out "\"" }
    function skip_literal(q,   c) {
      for (i++; i <= n; i++) { c = substr($0, i, 1); if (c == "\\") i++; else if (c == q) break }
      out = out q q; i++
    }
    function step(   two, c) {
      two = substr($0, i, 2); c = substr($0, i, 1)
      if (two == "//") i = n + 1
      else if (two == "/*") { comment = 1; i += 2 }
      else if (substr($0, i, 3) == "\"\"\"") { text = 1; i += 3; out = out "\"" }
      else if (c == "\"" || c == "\047") skip_literal(c)
      else { out = out c; i++ }
    }
    FNR == 1 { comment = 0; text = 0 }
    { n = length($0); i = 1; out = ""
      while (i <= n) { if (comment) skip_block(); else if (text) skip_text(); else step() }
      print out }
  ' "$@"
}

# java <mode> <file> [argument]: questions about the structure of one Java file.
#   callers: the method holding each call of, or method reference to, the argument
#   claim | offer: the ways past the bound of a second brief
#   sent: the publish calls of carryOut that do not stand in the if of enterSecondGathering
#   early: publish calls of enterSecondGathering on a line before the one that calls briefedAgain
#   replay: what the handler of BRIEFED_AGAIN lacks
java() {
  clean "$2" | awk -v mode="$1" -v want="${3:-}" '
    function pairs(   i, c, np, nb, ps, bs) {
      for (i = 1; i <= len; i++) {
        c = substr(s, i, 1)
        if (c == "(") ps[++np] = i
        else if (c == ")" && np) close_of[ps[np--]] = i
        else if (c == "{") { bs[++nb] = i; opens[++count] = i }
        else if (c == "}" && nb) close_of[bs[nb--]] = i
      }
    }
    function line_of(p,   t) { t = substr(s, 1, p); return gsub(/\n/, "", t) + 1 }
    function header(b,   i) {
      for (i = b - 1; i > 0; i--) if (index(";{}", substr(s, i, 1))) break
      return substr(s, i + 1, b - i - 1)
    }
    function is_type(h) { return h ~ /(^|[^A-Za-z0-9_.])(class|interface|enum|record)[ \t\n]+[A-Za-z_]/ }
    function name_of(h) {
      gsub(/@[A-Za-z_.]+([ \t\n]*\([^()]*\))?/, " ", h)
      if (!match(h, /[A-Za-z_][A-Za-z0-9_]*[ \t\n]*\(/)) return ""
      h = substr(h, RSTART, RLENGTH); sub(/[ \t\n]*\($/, "", h); return h
    }
    # The outermost block around p that is not a type body: the method p stands in.
    function method_block(p,   i, b) {
      for (i = 1; i <= count; i++) { b = opens[i]; if (b < p && close_of[b] > p && !is_type(header(b))) return b }
      return 0
    }
    function body_of(name,   i, b) {
      for (i = 1; i <= count; i++) { b = opens[i]; if (name_of(header(b)) == name && method_block(b + 1) == b) return b }
      return 0
    }
    function inner(p,   i, b, best) {
      for (i = 1; i <= count; i++) { b = opens[i]; if (b < p && close_of[b] > p) best = b }
      return best
    }
    # Every match of re between from and to, as positions in found[1..n].
    function find(re, from, to,   t, at, n) {
      t = substr(s, from, to - from); at = from
      while (match(t, re)) { found[++n] = at + RSTART - 1; at += RSTART + RLENGTH - 1; t = substr(t, RSTART + RLENGTH) }
      return n
    }
    # The if statements between from and to: condition without spaces and the range of the then branch.
    function ifs(from, to,   k, n, p, o, q) {
      n = find("(^|[^A-Za-z0-9_])if[ \t\n]*\\(", from, to); nif = 0
      for (k = 1; k <= n; k++) {
        p = found[k]; o = p + index(substr(s, p), "(") - 1
        q = close_of[o] + 1; while (substr(s, q, 1) ~ /[ \t\n]/) q++
        nif++; at_if[nif] = p; cond[nif] = bare(substr(s, o + 1, close_of[o] - o - 1))
        then_from[nif] = q; braced[nif] = (substr(s, q, 1) == "{")
        then_to[nif] = braced[nif] ? close_of[q] : q + index(substr(s, q), ";") - 1
      }
    }
    function wraps(c,   i, d, x) {
      if (substr(c, 1, 1) != "(" || substr(c, length(c)) != ")") return 0
      for (i = 1; i < length(c); i++) { x = substr(c, i, 1); d += (x == "(") - (x == ")"); if (!d) return 0 }
      return 1
    }
    function bare(c) { gsub(/[ \t\n]/, "", c); while (wraps(c)) c = substr(c, 2, length(c) - 2); return c }
    # Splits c at the operator op outside parentheses into term[1..n].
    function split_top(c, op,   i, d, x, n, last) {
      last = 1
      for (i = 1; i <= length(c); i++) {
        x = substr(c, i, 1); d += (x == "(") - (x == ")")
        if (!d && substr(c, i, 2) == op) { term[++n] = bare(substr(c, last, i - last)); last = i + 2; i++ }
      }
      term[++n] = bare(substr(c, last)); return n
    }
    function has_term(c, op, re,   k, n) { n = split_top(c, op); for (k = 1; k <= n; k++) if (term[k] ~ re) return 1; return 0 }
    # An earlier if on the way to t that returns the refusal when the bad term holds.
    function refused(i, t, bad, refusal,   b, body) {
      b = inner(at_if[i])
      if (at_if[i] >= t || close_of[b] < t || then_to[i] >= t || !has_term(cond[i], "||", bad)) return 0
      body = substr(s, then_from[i], then_to[i] - then_from[i] + 1); gsub(/[ \t\n]/, "", body)
      return body ~ ("(^|[;{])return" refusal ";[}]?$")
    }
    function enclosed(i, t, good) {
      return then_from[i] <= t && then_to[i] >= t && split_top(cond[i], "||") == 1 && has_term(cond[i], "&&", good)
    }
    function guarded(t, bad, good, refusal,   i) {
      for (i = 1; i <= nif; i++) if (refused(i, t, bad, refusal) || enclosed(i, t, good)) return 1
      return 0
    }
    # The returns of a body whose value is not the refusal, added to target[1..nt].
    function returns(b, refusal,   k, n, p, v) {
      n = find("(^|[^A-Za-z0-9_])return[^A-Za-z0-9_]", b, close_of[b])
      for (k = 1; k <= n; k++) {
        p = found[k] + index(substr(s, found[k]), "return") + 5
        v = substr(s, p, index(substr(s, p), ";") - 1); gsub(/[ \t\n]/, "", v)
        if (v !~ ("^" refusal "$")) target[++nt] = p
      }
    }
    function judge_claim(   b, k, n) {
      if (!(b = body_of("claim"))) { print "there is no method claim"; return }
      n = find("(^|[^A-Za-z0-9_.]|this\\.)asks[ \t\n]*=[^=]", b, close_of[b])
      for (k = 1; k <= n; k++) target[++nt] = found[k] + 1
      returns(b, "false"); ifs(b, close_of[b])
      if (!nt) print "claim takes nothing"
      for (k = 1; k <= nt; k++)
        if (!guarded(target[k], "^((this\\.)?taken\\(\\)|!(this\\.)?asks\\.isEmpty\\(\\))$", "^(!(this\\.)?taken\\(\\)|(this\\.)?asks\\.isEmpty\\(\\))$", "false"))
          print "line " line_of(target[k]) ": claim does not refuse when taken() holds"
    }
    function judge_offer(   b, k, t) {
      if (!(b = body_of("offer"))) { print "there is no method offer"; return }
      returns(b, "Optional\\.empty\\(\\)"); ifs(b, close_of[b])
      for (k = 1; k <= nt; k++) {
        t = target[k]
        if (!guarded(t, "^!(this\\.)?enabled\\(\\)$", "^(this\\.)?enabled\\(\\)$", "Optional\\.empty\\(\\)"))
          print "line " line_of(t) ": offer can return a tool when enabled() does not hold"
        if (!guarded(t, "^([A-Za-z0-9_]+\\.)*secondBrief\\.taken\\(\\)$", "^!([A-Za-z0-9_]+\\.)*secondBrief\\.taken\\(\\)$", "Optional\\.empty\\(\\)"))
          print "line " line_of(t) ": offer can return a tool when the second brief is taken"
      }
    }
    function judge_sent(   b, k, n, i, ok, call) {
      if (!(b = body_of("carryOut"))) { print "there is no method carryOut"; return }
      n = find("(^|[^A-Za-z0-9_])(publish|publishDirected)[ \t\n]*\\(", b, close_of[b])
      if (!n) { print "carryOut has no call of publish or publishDirected"; return }
      for (k = 1; k <= n; k++) call[k] = found[k] + 1
      ifs(b, close_of[b])
      for (k = 1; k <= n; k++) {
        ok = 0
        for (i = 1; i <= nif; i++)
          if (braced[i] && then_from[i] < call[k] && then_to[i] > call[k] && is_entry(cond[i])) ok = 1
        if (!ok) print "line " line_of(call[k]) ": carryOut publishes outside the if of enterSecondGathering"
      }
    }
    # The condition is the call of enterSecondGathering and nothing else.
    function is_entry(c,   o, i, d, x) {
      if (c !~ /^([A-Za-z0-9_]+\.)*enterSecondGathering\(/) return 0
      for (i = index(c, "("); i <= length(c); i++) {
        x = substr(c, i, 1); d += (x == "(") - (x == ")")
        if (!d) return i == length(c)
      }
      return 0
    }
    function judge_early(   b, k, n, logged) {
      if (!(b = body_of("enterSecondGathering"))) { print "there is no method enterSecondGathering"; return }
      if (!find("(^|[^A-Za-z0-9_])briefedAgain[ \t\n]*\\(", b, close_of[b])) { print "enterSecondGathering does not call briefedAgain"; return }
      logged = line_of(found[1] + 1)
      n = find("(^|[^A-Za-z0-9_])(publish|publishDirected)[ \t\n]*\\(", b, close_of[b])
      for (k = 1; k <= n; k++)
        if (line_of(found[k] + 1) < logged) print "line " line_of(found[k] + 1) ": enterSecondGathering publishes before briefedAgain"
    }
    function judge_replay(   p, o, i, d, x, entry, name, b) {
      if (!match(s, /(entry|put)[ \t\n]*\([ \t\n]*([A-Za-z_]+\.)*BRIEFED_AGAIN[ \t\n]*,/)) { print "no handler is registered for BRIEFED_AGAIN"; return }
      o = RSTART + index(substr(s, RSTART), "(") - 1
      entry = substr(s, o, close_of[o] - o + 1)
      if (match(entry, /::[ \t\n]*[A-Za-z_][A-Za-z0-9_]*/)) {
        name = substr(entry, RSTART + 2, RLENGTH - 2); gsub(/[ \t\n]/, "", name)
        b = body_of(name); entry = b ? substr(s, b, close_of[b] - b) : ""
      }
      if (entry !~ /\.[ \t\n]*secondBrief[ \t\n]*\.[ \t\n]*claim[ \t\n]*\(/) print "the handler of BRIEFED_AGAIN does not call claim on the secondBrief of the thread"
    }
    function judge_callers(   k, n, p, b, name) {
      n = find("(^|[^A-Za-z0-9_])" want "[ \t\n]*\\(|::[ \t\n]*" want "([^A-Za-z0-9_]|$)", 1, len + 1)
      for (k = 1; k <= n; k++) {
        p = found[k] + index(substr(s, found[k]), want) - 1
        b = method_block(p)
        if (!b && declares(p)) continue
        name = b ? name_of(header(b)) : ""
        print (name == "" ? "-" : name) "\t" line_of(p)
      }
    }
    # A declaration has its return type before the name, at the level of a type body.
    function declares(p,   h) {
      h = header(p); sub(/[ \t\n]+$/, "", h)
      return h ~ /[A-Za-z0-9_>\]]$/ && h !~ /[=(.:]/
    }
    { s = s $0 "\n" }
    END {
      len = length(s); pairs()
      if (mode == "claim") judge_claim()
      else if (mode == "offer") judge_offer()
      else if (mode == "sent") judge_sent()
      else if (mode == "early") judge_early()
      else if (mode == "replay") judge_replay()
      else judge_callers()
    }'
}

# report <case> <file> <findings>: one violation for each finding.
report() {
  local line
  while IFS= read -r line; do
    [ -n "${line}" ] && arch_fail "$1" "$2: ${line}"
  done <<<"$3"
}

# Case not-the-models-call: only carryOut of SecondBrief calls, or refers to, enterSecondGathering.
not_the_models_call() {
  local file name line
  while IFS= read -r file; do
    [[ "${file}" == *.java ]] || continue
    while IFS=$'\t' read -r name line; do
      [ -n "${line}" ] || continue
      [ "${file}" = "./${brief}" ] && [ "${name}" = carryOut ] && continue
      arch_fail not-the-models-call "${file}:${line}: a second gathering is started outside carryOut of SecondBrief (method: ${name})"
    done < <(java callers "${file}" enterSecondGathering)
  done < <(arch_read_production_code 'enterSecondGathering' | cut -d: -f1 | sort -u)
}

# Case unbounded: claim refuses a second time, and offer gives no tool when off or spent.
unbounded() {
  report unbounded "${brief_state}" "$(java claim "${brief_state}")"
  report unbounded "${brief}" "$(java offer "${brief}")"
}

# Case sent-before-logged.
sent_before_logged() {
  report sent-before-logged "${brief}" "$(java sent "${brief}")"
  report sent-before-logged "${orch}" "$(java early "${orch}")"
}

# Case bound-not-replayed.
bound_not_replayed() {
  report bound-not-replayed "${reducer}" "$(java replay "${reducer}")"
}

# Case proving-tests-kept: a method of each name stands in the test sources; annotations are not judged.
tests_kept() {
  local t sources="" tests=agent-runtime/src/test/java
  local -a files=()
  [ ! -d "${tests}" ] || mapfile -d '' files < <(find "${tests}" -type f -name '*.java' -print0)
  [ "${#files[@]}" -eq 0 ] || sources="$(clean "${files[@]}" | tr '\n' ' ')"
  for t in aCallOfTheToolGathersAgainAndTheSecondSynthesisCarriesNoTool \
    aRestartedCoordinatorSendsTheBriefAgainAndOffersNoSecondOne withoutTheSettingNoToolIsOffered \
    analystsAndUnknownNamesAreRefusedInsideTheCallAndNothingIsSpent; do
    grep -qE "(void|boolean|int|[A-Z][A-Za-z0-9_]*|>|\]) +${t} *\(" <<<"${sources}" ||
      arch_fail proving-tests-kept "the test ${t} is gone from ${tests}"
  done
}

# Case nothing-read: with a file of PATHS missing, no other case is judged.
for p in "${paths[@]}"; do
  [ -f "${p}" ] || arch_fail nothing-read "${p} is missing, so nothing was checked"
done
if [ "${FAILURES}" -eq 0 ]; then
  not_the_models_call
  unbounded
  sent_before_logged
  bound_not_replayed
  tests_kept
fi
arch_done
