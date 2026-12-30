#!/usr/bin/env bash
# Rule: no-answer-is-a-state
# ADL: ASSERT [no-answer-is-a-state] a published answer never consists only of table-protocol lines: a synthesis result that is empty or holds only such lines, and a discussion whose contributions all lack findings, close as not answered with a message that says what could not be answered and a way around it, without a second synthesis call, and a fitness trial that closed so passes no gate
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: the production-code reader, awk over the method bodies of the Java and Go sources (comments dropped), and awk over the test sources for the proving tests.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init no-answer-is-a-state "${1:-}"

base=agent-runtime/src/main/java/ai/kubemoot/agent
protocol="${base}/chat/ProtocolText.java"
orchestrator="${base}/nats/DiscussionOrchestrator.java"
wire="${base}/nats/CoordinatorWire.java"
evaluate=operator/pkg/fitnessscript/evaluate.go

# --- nothing-read: every file of PATHS exists, else no other case is judged.
for f in "${protocol}" "${orchestrator}" "${wire}" "${evaluate}"; do
  [ -f "${f}" ] || arch_fail nothing-read "${f} is missing, so nothing was checked"
done
[ "${FAILURES}" -eq 0 ] || arch_done

# Reading code, shared by the judge and the test scan: comments gone, punctuation in literals masked.
reading="$(
  cat <<'AWK'
function mask(c) { return index("(){};,=!", c) ? "_" : c }
function clean(line,    i, n, c, q, out) {
  gsub(/\/\*([^*]|\*+[^*\/])*\*+\//, " ", line)
  n = length(line); q = ""; out = ""
  for (i = 1; i <= n; i++) {
    c = substr(line, i, 1)
    if (q != "") {
      if (c == "\\") { out = out "__"; i++; continue }
      if (c == q) q = ""; else c = mask(c)
    } else if (c == "\"" || c == "'" || c == "`") q = c
    else if (substr(line, i, 2) == "//") break
    out = out c
  }
  return out
}
AWK
)"

# The judge. It prints one "case<TAB>finding" line per violation.
judge="$(
  cat <<'AWK'
# The position of the bracket that closes the one at position o.
function close_of(s, o,    i, n, c, d, open, shut) {
  open = substr(s, o, 1); shut = open == "(" ? ")" : "}"; n = length(s)
  for (i = o; i <= n; i++) {
    c = substr(s, i, 1)
    if (c == open) d++
    else if (c == shut && --d == 0) return i
  }
  return n
}
function trim(s) { gsub(/^ +| +$/, "", s); return s }
# The bodies of every Java declaration of a method, joined.
function body(f, name,    s, off, at, o, c, b, all) {
  s = CODE[f]; off = 0
  while (match(substr(s, off + 1), "[]>A-Za-z0-9_] +" name " *\\(")) {
    at = off + RSTART; o = off + RSTART + RLENGTH - 1; off = o
    if (substr(s, at - 2, 3) == "new") continue
    c = close_of(s, o)
    if (!match(substr(s, c + 1, 200), /^ *(throws [A-Za-z0-9_., ]+)?\{/)) continue
    b = c + RLENGTH
    all = all " " substr(s, b + 1, close_of(s, b) - b - 1) ";"
  }
  return all
}
# The body of a Go function.
function gobody(f, name,    s, c, b) {
  s = CODE[f]
  if (!match(s, "func " name " *\\(")) return ""
  c = close_of(s, RSTART + RLENGTH - 1)
  b = c + index(substr(s, c + 1), "{")
  return substr(s, b + 1, close_of(s, b) - b - 1)
}
# Statements of a body, split at ; { } outside parentheses.
function statements(s, out,    i, n, c, d, cur, k) {
  split("", out); n = length(s)
  for (i = 1; i <= n; i++) {
    c = substr(s, i, 1)
    if (c == "(") d++
    else if (c == ")") d--
    if (d == 0 && (c == ";" || c == "{" || c == "}")) { k = keep(out, k, cur); cur = "" }
    else cur = cur c
  }
  return keep(out, k, cur)
}
function keep(out, k, s) {
  s = trim(s)
  if (s != "") out[++k] = s
  return k
}
# The arguments of the call whose "(" is at o, split at top-level commas.
function args(s, o, out,    i, c, d, cur, k, end) {
  split("", out); end = close_of(s, o)
  for (i = o + 1; i < end; i++) {
    c = substr(s, i, 1)
    if (c == "(" || c == "{") d++
    else if (c == ")" || c == "}") d--
    if (d == 0 && c == ",") { out[++k] = trim(cur); cur = "" }
    else cur = cur c
  }
  if (trim(cur) != "") out[++k] = trim(cur)
  return k
}
# Every call of one of the names: its whole text into out.
function calls(s, names, out,    off, o, k) {
  split("", out); off = 0; s = " " s
  while (match(substr(s, off + 1), "[^A-Za-z0-9_](" names ") *\\(")) {
    o = off + RSTART + RLENGTH - 1
    out[++k] = substr(s, off + RSTART + 1, close_of(s, o) - off - RSTART)
    off = o
  }
  return k
}
function without(s, re,    o) {
  while (match(s, re)) {
    o = RSTART + RLENGTH - 1
    s = substr(s, 1, RSTART - 1) " X " substr(s, close_of(s, o) + 1)
  }
  return s
}
function word(s, w) { return match(s, "(^|[^A-Za-z0-9_.])" w "([^A-Za-z0-9_(]|$)") > 0 }
# True when s holds the seed or a name tainted so far.
function holds(s, seed, t,    v) {
  if (s ~ seed) return 1
  for (v in t) if (word(s, v)) return 1
  return 0
}
# Taints the name a statement assigns from the seed, and clears a name assigned from anything else.
function flow(st, seed, t,    lhs, op) {
  if (!match(st, /[A-Za-z0-9_]+ *[+:]?=/) || substr(st, RSTART + RLENGTH, 1) == "=") return
  op = substr(st, RSTART, RLENGTH); lhs = op; gsub(/[ +:=]/, "", lhs)
  if (holds(substr(st, RSTART + RLENGTH), seed, t)) t[lhs] = 1
  else if (op !~ /\+=/) delete t[lhs]
}
# The blocks run when a condition holding the seed, not negated, is true.
function guarded(s, seed,    st, n, i, t, off, o, c, b, cond, out) {
  n = statements(s, st)
  for (i = 1; i <= n; i++) flow(st[i], seed, t)
  off = 0
  while (match(substr(s, off + 1), /(^|[^A-Za-z0-9_])if *\(/)) {
    o = off + RSTART + RLENGTH - 1; off = o
    c = close_of(s, o); cond = substr(s, o + 1, c - o - 1)
    if (!holds(cond, seed, t) || negated(cond, seed, t)) continue
    b = c + 1
    while (substr(s, b, 1) == " ") b++
    if (substr(s, b, 1) == "{") out = out " " substr(s, b + 1, close_of(s, b) - b - 1) ";"
    else out = out " " substr(s, b, index(substr(s, b), ";")) " "
  }
  return out
}
function negated(cond, seed, t,    v) {
  if (cond ~ ("! *\\(? *([A-Za-z0-9_]+\\.)*(" seed ")")) return 1
  for (v in t) if (cond ~ ("! *" v "([^A-Za-z0-9_]|$)")) return 1
  return cond ~ /== *false/
}
function report(c, m) { print c "\t" m }

# --- published-unchecked
function published(name, seed,    b, st, n, i, t) {
  b = body("orch", name)
  if (b !~ /(^|[^A-Za-z0-9_])publishable *\(/) {
    report("published-unchecked", name " of DiscussionOrchestrator does not take its text from publishable"); return
  }
  n = statements(without(b, "publishable *\\("), st)
  for (i = 1; i <= n; i++) {
    flow(st[i], seed, t)
    if (unchecked_sink(st[i], seed, t)) report("published-unchecked", name " publishes model text that did not go through publishable: " st[i])
  }
}
function unchecked_sink(st, seed, t,    c, a, m, j, k, i) {
  m = calls(st, "completeSynthesisPhase|closeThread|closeWith|beginRatification|publishToThread|revise", c)
  for (j = 1; j <= m; j++) {
    k = args(c[j], index(c[j], "("), a)
    for (i = 1; i <= k; i++) if (holds(a[i], seed, t)) return 1
  }
  return 0
}
function publishable_asks() {
  if (body("orch", "publishable") !~ /ProtocolText\.isNoAnswer *\(/)
    report("published-unchecked", "publishable does not ask ProtocolText.isNoAnswer")
}

# --- empty-synthesis-not-recorded and no-best-effort-message
function empty_close(    b, c, m, j, a, k) {
  b = body("orch", "handleEmptySynthesisResponse")
  m = calls(b, "closeThread|closeWith|completeSynthesisPhase", c)
  if (!m) report("empty-synthesis-not-recorded", "handleEmptySynthesisResponse does not close the thread")
  for (j = 1; j <= m; j++) {
    k = args(c[j], index(c[j], "("), a)
    if (!outcome_is_no_answer(b, c[j], a, k))
      report("empty-synthesis-not-recorded", "handleEmptySynthesisResponse closes without the outcome CoordinatorWire.NO_ANSWER: " c[j])
    if (!holds_after(b, a[3], "unansweredResponse *\\("))
      report("no-best-effort-message", "handleEmptySynthesisResponse does not close with the text of unansweredResponse: " a[3])
  }
}
# completeSynthesisPhase takes the outcome last, as the two close methods do.
function outcome_is_no_answer(b, call, a, k) { return holds_after(b, a[k], "CoordinatorWire\\.NO_ANSWER$") }
function holds_after(b, expr, seed,    st, n, i, t) {
  n = statements(b, st)
  for (i = 1; i <= n; i++) flow(st[i], seed, t)
  return holds(expr, seed, t)
}
function falls_back(    st, n, i, last) {
  n = statements(body("orch", "unansweredResponse"), st)
  for (i = 1; i <= n; i++) if (st[i] ~ /^return /) last = st[i]
  if (last !~ /DiscussionFacts(\.|::)noAnswerText/)
    report("no-best-effort-message", "unansweredResponse does not fall back to DiscussionFacts.noAnswerText")
}

# --- second-synthesis
function second_synthesis(    b) {
  b = " " body("orch", "handleEmptySynthesisResponse")
  gsub(/lastSimpleCall/, "lastSimple", b)
  if (b ~ /[^A-Za-z0-9_](synthesize|beginSynthesis|runSynthesis) *\(/ || b ~ /chatService *\. *([A-Za-z0-9_]*(Call|Chat|chat)[A-Za-z0-9_]*|call[A-Za-z0-9_]*|generate[A-Za-z0-9_]*) *\(/)
    report("second-synthesis", "handleEmptySynthesisResponse asks a model again")
}

# --- without-findings-synthesized
function without_findings(    b, held, c, m, j, a, k) {
  b = body("orch", "storedResultsForSynthesis")
  held = guarded(b, "DiscussionFacts\\.onlyWithoutFindings *\\(")
  if (held == "") { report("without-findings-synthesized", "storedResultsForSynthesis does not test DiscussionFacts.onlyWithoutFindings"); return }
  m = calls(held, "closeThread|closeWith|completeSynthesisPhase", c)
  for (j = 1; j <= m; j++) {
    k = args(c[j], index(c[j], "("), a)
    if (outcome_is_no_answer(b, c[j], a, k)) return
  }
  report("without-findings-synthesized", "storedResultsForSynthesis does not close with CoordinatorWire.NO_ANSWER when no contribution has findings")
}

# --- outcome-not-marked
function outcome_marked(    held) {
  held = guarded(body("orch", "synthesisMetadata"), "CoordinatorWire\\.isUnanswered *\\(")
  if (held !~ /(put|of) *\( *(FIELD_OUTCOME|"outcome") *, *CoordinatorWire\.NO_ANSWER *\)/)
    report("outcome-not-marked", "synthesisMetadata does not put the outcome CoordinatorWire.NO_ANSWER when CoordinatorWire.isUnanswered holds")
}
function unanswered_both(    b) {
  b = body("wire", "isUnanswered")
  if (!word_in(b, "NO_ANSWER") || !word_in(b, "NO_DATA") || b ~ /&&|!/)
    report("outcome-not-marked", "isUnanswered does not hold for both NO_ANSWER and NO_DATA")
}
function word_in(s, w) { return s ~ ("(^|[^A-Za-z0-9_])" w "([^A-Za-z0-9_]|$)") }

# --- gates-pass
function tests_closed(    b) {
  b = guarded(gobody_if(gobody("eval", "noAnswer")), "closedUnanswered *\\(")
  if (b !~ /return / || b ~ /return *"" *;/)
    report("gates-pass", "noAnswer does not test closedUnanswered and give a reason")
}
# Go writes a condition without parentheses: add them, so guarded reads it.
function gobody_if(s,    out, head) {
  while (match(s, /(^|[^A-Za-z0-9_])if [^{]*\{/)) {
    head = substr(s, RSTART, RLENGTH - 1)
    sub(/if /, "if (", head)
    out = out substr(s, 1, RSTART - 1) head ") {"
    s = substr(s, RSTART + RLENGTH)
  }
  return out s
}
function run_fails(    b, off, o, head, why, cond) {
  b = gobody("eval", "EvaluateRunAssertion")
  if (match(b, /[A-Za-z0-9_]+ *:?= *noAnswer *\(/)) { why = substr(b, RSTART, RLENGTH); sub(/ *:?=.*/, "", why) }
  off = 0
  while (why != "" && match(substr(b, off + 1), /(^|[^A-Za-z0-9_])if [^{]*\{/)) {
    o = off + RSTART + RLENGTH - 1
    head = substr(b, off + RSTART, RLENGTH - 1); cond = head
    sub(/^.*if /, "", cond); sub(/^.*;/, "", cond)
    if (reason_only(cond, why) && fails(substr(b, o + 1, close_of(b, o) - o - 1)) && substr(b, 1, off + RSTART - 1) !~ /return /) return
    off = o
  }
  report("gates-pass", "EvaluateRunAssertion does not fail a run for which noAnswer gives a reason")
}
# The condition is the reason alone; only the check of the POST itself may be left out of it.
function reason_only(cond, why) {
  gsub(/&& *a\.Kind *!= *KindPostReturns200|a\.Kind *!= *KindPostReturns200 *&&/, "", cond)
  return trim(cond) ~ ("^" why " *!= *\"\"$")
}
function fails(block) { return block ~ /return +AssertionResult *\{/ && block !~ /Passed: *true/ }

{
  path = $0; sub(/:.*/, "", path)
  line = $0; sub(/^[^:]*:[0-9]+:/, "", line)
  key = ""
  if (path ~ /\/DiscussionOrchestrator\.java$/) key = "orch"
  else if (path ~ /\/CoordinatorWire\.java$/) key = "wire"
  else if (path == "./operator/pkg/fitnessscript/evaluate.go") key = "eval"
  if (key != "") CODE[key] = CODE[key] " " clean(line) (key == "eval" ? go_end(clean(line)) : "")
}
# A Go statement ends with its line.
function go_end(s) { return s ~ /[A-Za-z0-9_")\]}] *$/ ? ";" : "" }
END {
  published("runSynthesis", "\\.text *\\(\\)")
  published("completeDirectAnswer", "(^|[^A-Za-z0-9_.])brief([^A-Za-z0-9_]|$)")
  published("reviseDraft", "\\.text *\\(\\)")
  publishable_asks()
  empty_close()
  falls_back()
  second_synthesis()
  without_findings()
  outcome_marked()
  unanswered_both()
  tests_closed()
  run_fails()
}
AWK
)"

# --- published-unchecked, empty-synthesis-not-recorded, no-best-effort-message, second-synthesis,
# --- without-findings-synthesized, outcome-not-marked, gates-pass: the judge over the sources of PATHS.
# --- other-closes-unchanged: an allowance, honored because only the closes of handleEmptySynthesisResponse and of
# --- the discussion without findings are judged.
if ! code="$(arch_read_production_code)"; then code=""; fi
findings="$(awk "${reading}${judge}" <<<"${code}")" || arch_fail nothing-read "awk could not read the sources"
while IFS=$'\t' read -r case_id message; do
  [ -n "${case_id}" ] && arch_fail "${case_id}" "${message}"
done <<<"${findings}"

# --- proving-tests-kept: each proving test stands as a method or function in the test sources.
print_clean="{ print clean(\$0) }"
declared="$(
  find . \( -name node_modules -o -name .git -o -path ./architecture -o -name build -o -name target \) -prune \
    -o -type f \( -path '*/src/test/*.java' -o -name '*_test.go' \) -print0 |
    xargs -0 -r awk "${reading}${print_clean}"
)"
for t in emptyAndProtocolOnlyTextIsNoAnswer textWithAnythingElseIsAnAnswer aProtocolOnlySynthesisIsNeverPublished \
  whenNoContributionHasAFindingThereIsNoSynthesisCall oneContributionWithFindingsRunsSynthesisWhichIsToldOfTheOther \
  TestAClosedUnansweredRunPassesNoGate; do
  grep -qE "(^|[^A-Za-z0-9_])(void|func( *\([^)]*\))?) +${t} *[([]" <<<"${declared}" ||
    arch_fail proving-tests-kept "the test ${t} is gone"
done
arch_done
