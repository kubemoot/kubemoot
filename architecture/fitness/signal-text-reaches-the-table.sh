#!/usr/bin/env bash
# Rule: signal-text-reaches-the-table
# ADL: ASSERT [signal-text-reaches-the-table] what an agent writes in the reply that calls its signal is part of its contribution: it is kept for the turn, made harmless, and posted ahead of the closing reply through the contribution's one cap, a turn with no carried text and no words in its signal call posts exactly what it posted before, and the words of an agreeing call lead the contribution as they lead a concern's
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: the production-code reader, awk over the method bodies of the four Java sources (comments dropped, forward data flow), and grep over the test sources for the proving tests.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init signal-text-reaches-the-table "${1:-}"

base=agent-runtime/src/main/java/ai/kubemoot/agent
chat="${base}/chat/ChatService.java"
turn="${base}/chat/TurnContribution.java"
subscriber="${base}/nats/DiscussionSubscriber.java"
verdicts="${base}/nats/SignalVerdicts.java"

# --- nothing-read: every file of PATHS exists, else no other case is judged.
for f in "${chat}" "${turn}" "${subscriber}" "${verdicts}"; do
  [ -f "${f}" ] || arch_fail nothing-read "${f} is missing, so nothing was checked"
done
[ "${FAILURES}" -eq 0 ] || arch_done

# The judge. It prints one "case<TAB>finding" line per violation.
judge="$(
  cat <<'AWK'
# --- reading: ./path:line:text lines into one string of code per file, comments gone, punctuation in literals masked.
function mask(c) { return index("(){};,=", c) ? "_" : c }
function clean(line,    i, n, c, q, out) {
  n = length(line); q = ""; out = ""
  for (i = 1; i <= n; i++) {
    c = substr(line, i, 1)
    if (q != "") {
      if (c == "\\") { out = out "__"; i++; continue }
      if (c == q) q = ""; else c = mask(c)
    } else if (c == "\"" || c == "'") q = c
    else if (substr(line, i, 2) == "//") break
    out = out c
  }
  return out
}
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
# Every declaration of a method: fills BODY[1..] and PARAMS[1..], returns how many.
function methods(f, name,    s, off, at, o, c, rest, b, n) {
  s = CODE[f]; off = 0; n = 0
  while (match(substr(s, off + 1), "[]>A-Za-z0-9_] +" name " *\\(")) {
    at = off + RSTART; o = off + RSTART + RLENGTH - 1; off = o
    if (substr(s, at - 2, 3) == "new") continue
    c = close_of(s, o); rest = substr(s, c + 1, 200)
    if (!match(rest, /^ *(throws [A-Za-z0-9_., ]+)?\{/)) continue
    b = c + RLENGTH
    PARAMS[++n] = substr(s, o + 1, c - o - 1)
    BODY[n] = substr(s, b + 1, close_of(s, b) - b - 1)
  }
  return n
}
function body(f, name,    i, n, all) {
  n = methods(f, name)
  for (i = 1; i <= n; i++) all = all " " BODY[i] ";"
  return all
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
function trim(s) { gsub(/^ +| +$/, "", s); return s }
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
# Every call matching re (which ends at its "("): its whole text into out.
function calls(s, re, out,    off, o, k) {
  split("", out); off = 0
  while (match(substr(s, off + 1), re)) {
    o = off + RSTART + RLENGTH - 1
    out[++k] = substr(s, off + RSTART, close_of(s, o) - off - RSTART + 1)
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
function word(s, w) { return match(s, "(^|[^A-Za-z0-9_.\"])" w "([^A-Za-z0-9_(]|$)") > 0 }
# True when s holds the seed or a name tainted so far.
function holds(s, seed, t,    v) {
  if (s ~ seed) return 1
  for (v in t) if (word(s, v)) return 1
  return 0
}
# Taints the name a statement assigns when its right side holds the seed or a tainted name.
function flow(st, seed, t,    lhs) {
  if (!match(st, /[A-Za-z0-9_]+ *\+?=/) || substr(st, RSTART + RLENGTH, 1) == "=") return
  lhs = substr(st, RSTART, RLENGTH); gsub(/[ +=]/, "", lhs)
  if (holds(substr(st, RSTART + RLENGTH), seed, t)) t[lhs] = 1
}
function taint(s, seed, t,    st, n, i) {
  split("", t); n = statements(s, st)
  for (i = 1; i <= n; i++) flow(st[i], seed, t)
}
function report(c, m) { print c "\t" m }

# --- closing-reply-alone
function reply_alone(    b) {
  b = body("sub", "publishFromReplyText")
  if (b == "") { report("closing-reply-alone", "DiscussionSubscriber has no publishFromReplyText"); return }
  reply_contributions(b)
  reply_order(b)
}
function reply_contributions(b,    st, n, i, t, c, m, j, a) {
  n = statements(b, st)
  for (i = 1; i <= n; i++) {
    flow(st[i], BESIDE, t)
    m = calls(st[i], "(^|[^A-Za-z0-9_])contribution *\\(", c)
    for (j = 1; j <= m; j++) {
      args(c[j], index(c[j], "("), a)
      if (!holds(a[1], BESIDE, t)) report("closing-reply-alone", "publishFromReplyText gives contribution a text without beside: " a[1])
    }
  }
}
function reply_order(b) {
  if (!ordered(b, "TurnContribution\\.join *\\(", 1, BESIDE))
    report("closing-reply-alone", "publishFromReplyText does not join beside ahead of the agreeing reply")
  if (!ordered(b, "TurnContribution\\.leading *\\(", 2, BESIDE))
    report("closing-reply-alone", "publishFromReplyText does not add beside after the stated concern with TurnContribution.leading")
}
# True when some call matching re has beside in argument pos and not in the other.
function ordered(b, re, pos, seed,    st, n, i, t, c, m, j, a) {
  n = statements(b, st)
  for (i = 1; i <= n; i++) {
    flow(st[i], seed, t)
    m = calls(st[i], re, c)
    for (j = 1; j <= m; j++) {
      args(c[j], index(c[j], "("), a)
      if (holds(a[pos], seed, t) && !holds(a[3 - pos], seed, t)) return 1
    }
  }
  return 0
}
function returns_hold(b, seed,    st, n, i, t, seen) {
  n = statements(b, st)
  for (i = 1; i <= n; i++) {
    flow(st[i], seed, t)
    if (st[i] ~ /(^|[ )])return / && holds(st[i], seed, t)) seen = 1
  }
  return seen
}
function finding_keeps(    b) {
  b = body("ver", "contribution")
  if (!ordered(b, "TurnContribution\\.join *\\(", 1, BARE) || !returns_hold(b, BARE))
    report("closing-reply-alone", "SignalVerdicts.Finding.contribution leaves beside out")
  if (!returns_hold(body("ver", "after"), BARE))
    report("closing-reply-alone", "SignalVerdicts.Finding.after leaves beside out")
}
function verdict_finding(    c, m, j, used) {
  m = calls(body("sub", "publishVerdict"), "new +(SignalVerdicts\\.)?Finding *\\(", c)
  for (j = 1; j <= m; j++) {
    if (c[j] !~ /result\./) continue
    used = 1
    if (c[j] !~ /result\.beside\(\)/) report("closing-reply-alone", "publishVerdict builds the Finding without result.beside()")
  }
  if (!used) report("closing-reply-alone", "publishVerdict builds no Finding from the result")
}
function no_contribution(    st, n, i, t, b) {
  b = body("sub", "hasNoContributionToPublish"); n = statements(b, st)
  if (b == "") report("closing-reply-alone", "DiscussionSubscriber has no hasNoContributionToPublish")
  for (i = 1; i <= n; i++) {
    flow(st[i], BESIDE, t)
    if (st[i] ~ /\.response\(\)/ && !holds(st[i], BESIDE, t))
      report("closing-reply-alone", "hasNoContributionToPublish judges the response without beside: " st[i])
  }
}

# --- agree-words-dropped
function agree_words() { agree_entry(); agreed_gate(); after_defuses() }
function agree_entry(    c, m, j, a, k) {
  m = calls(CODE["ver"], "put *\\( *(SignalEffect\\.)?AGREE *,", c)
  if (!m) report("agree-words-dropped", "SignalVerdicts has no AGREE entry")
  for (j = 1; j <= m; j++) {
    k = args(c[j], index(c[j], "("), a)
    entry_content(a[k])
  }
}
# The entry is a lambda or a method reference; every verdict it builds takes agreed(call) as its content.
function entry_content(entry,    name, st, n, i, t, c, m, j, a, built, seed) {
  if (match(entry, /::[A-Za-z0-9_]+$/)) { name = substr(entry, RSTART + 2); entry = body("ver", name) }
  else sub(/^[^>]*-> */, "", entry)
  seed = "\\.agreed *\\( *[A-Za-z0-9_]+ *\\)"
  n = statements(entry, st)
  for (i = 1; i <= n; i++) {
    flow(st[i], seed, t)
    m = calls(st[i], "(^|[^A-Za-z0-9_.])(verdict|new +Verdict) *\\(", c)
    for (j = 1; j <= m; j++) {
      args(c[j], index(c[j], "("), a); built = 1
      if (!holds(a[2], seed, t) || a[2] ~ /\?/)
        report("agree-words-dropped", "the AGREE entry builds its content without agreed(call): " a[2])
    }
  }
  if (!built) report("agree-words-dropped", "the AGREE entry builds no verdict with agreed(call)")
}
# agreed gives after the stated words exactly when the finding, the reason or the evidence holds a finding.
function agreed_gate(    n, p, call, st, i, k, flag, sets, gate, rets) {
  n = methods("ver", "agreed")
  if (n != 1) { report("agree-words-dropped", "SignalVerdicts.Finding has no single agreed"); return }
  split(PARAMS[1], p, ","); call = last_word(p[1])
  k = statements(BODY[1], st)
  for (i = 1; i <= k; i++) {
    if (match(st[i], /^boolean [A-Za-z0-9_]+ =/)) { flag = st[i]; sub(/^boolean /, "", flag); sub(/ =.*/, "", flag); gate = st[i] }
    if (flag != "" && st[i] ~ "(^|[^A-Za-z0-9_.])" flag " *[|&^]?=[^=]") sets++
    if (st[i] ~ /(^|[ )])return /) { rets++; if (st[i] != "return " flag " ? after(" call ".stated()) : contribution()") rets++ }
  }
  if (flag == "" || sets != 1 || rets != 1)
    report("agree-words-dropped", "agreed does not return after(" call ".stated()) on its finding test alone")
  else if (!finding_test(gate, call))
    report("agree-words-dropped", "agreed does not ask wroteFindings of the reply with the carried text, the reason and the evidence: " gate)
}
function finding_test(gate, call,    at, a, k, i, seen) {
  if (!match(gate, /= Stream\.of *\(/)) return 0
  at = RSTART + RLENGTH - 1
  if (substr(gate, close_of(gate, at) + 1) != ".anyMatch(DiscussionFacts::wroteFindings)") return 0
  k = args(gate, at, a)
  for (i = 1; i <= k; i++) seen[a[i]] = 1
  return ("TurnContribution.join(beside, text)" in seen) && ((call ".reason()") in seen) && ((call ".evidence()") in seen)
}
# Every return of after holds the defused words, unless there are no words; none holds them as given.
function after_defuses(    n, p, w, st, i, s, t, raw, safe, seed, none, clean_now) {
  n = methods("ver", "after")
  if (!n) { report("agree-words-dropped", "SignalVerdicts.Finding has no after"); return }
  split(PARAMS[1], p, ","); w = last_word(p[1])
  seed = "TurnContribution\\.defused *\\( *" w " *\\)"
  none = "^if *\\( *" w "\\.(isEmpty|isBlank)\\(\\) *\\)"
  n = statements(BODY[1], st)
  for (i = 1; i <= n; i++) {
    flow(st[i], seed, safe)
    if (st[i] ~ "^" w " *= *" seed "$") { clean_now = 1; safe[w] = 1 }
    s = without(st[i], "TurnContribution\\.defused *\\(")
    gsub(w "\\.(isEmpty|isBlank|length)\\(\\)", "X", s)
    if (!clean_now) flow(s, "(^|[^A-Za-z0-9_.])" w "([^A-Za-z0-9_(]|$)", raw)
    if (st[i] !~ /(^|[ )])return /) continue
    if (!clean_now && holds(s, "(^|[^A-Za-z0-9_.])" w "([^A-Za-z0-9_(]|$)", raw))
      report("agree-words-dropped", "after returns the words without TurnContribution.defused: " st[i])
    else if (!holds(st[i], seed, safe) && st[i - 1] !~ none && st[i] !~ none)
      report("agree-words-dropped", "after returns without the stated words: " st[i])
  }
}

# --- text-not-kept
function text_kept() {
  if (body("chat", "executeToolCalls") !~ /keepSignalText *\(/)
    report("text-not-kept", "executeToolCalls runs a reply's calls without keepSignalText")
  loop_returns()
  result_carries()
}
function loop_returns(    b, st, n, i, t) {
  b = body("chat", "callWithToolLoop"); n = statements(b, st)
  if (b !~ /withSignalText *\(/) report("text-not-kept", "callWithToolLoop never calls withSignalText")
  for (i = 1; i <= n; i++) {
    flow(st[i], "withSignalText *\\(", t)
    if (st[i] !~ /(^|[ )])return / || st[i] ~ /callWithToolLoop *\(/) continue
    if (!holds(st[i], "withSignalText *\\(", t)) report("text-not-kept", "callWithToolLoop returns without withSignalText: " st[i])
  }
}
function result_carries(    st, n, i, t, c, m, a, k, built) {
  n = statements(body("chat", "directLlmCallForCaller"), st)
  for (i = 1; i <= n; i++) {
    flow(st[i], "\\.beside\\(\\)", t)
    m = calls(st[i], "new +ChatResult *\\(", c)
    if (!m) continue
    built = 1; k = args(c[1], index(c[1], "("), a)
    if (!holds(a[k], "\\.beside\\(\\)", t)) report("text-not-kept", "directLlmCallForCaller builds the ChatResult without the loop's beside")
  }
  if (!built) report("text-not-kept", "directLlmCallForCaller builds no ChatResult")
}

# --- other-tools-text
function other_tools(    all, kept, st, n, i) {
  all = CODE["chat"]; kept = body("chat", "keepSignalText")
  if (gsub(ADDS, "&", all) > gsub(ADDS, "&", kept))
    report("other-tools-text", "ChatService adds to signalTexts outside keepSignalText")
  n = statements(kept, st)
  for (i = 1; i <= n; i++) {
    if (st[i] ~ ADDS) break
    if (guards_signal(st[i], st[i + 1])) return
  }
  report("other-tools-text", "keepSignalText does not return first for a reply with no signal call")
}
function guards_signal(cond, next_st) {
  if (cond !~ /^if *\(/ || cond !~ /handles/) return 0
  if (cond !~ /noneMatch|! *[A-Za-z0-9_.()]*\.stream\(\)\.anyMatch/) return 0
  if (top_level(cond) ~ /&&/) return 0
  return cond ~ /\) *return$/ || next_st == "return"
}
# The condition of an if, with every nested parenthesis removed.
function top_level(s,    i, n, c, d, out) {
  n = length(s)
  for (i = 1; i <= n; i++) {
    c = substr(s, i, 1)
    if (c == "(") d++
    else if (c == ")") d--
    else if (d == 1) out = out c
  }
  return out
}

# --- cap-bypassed
function cap() {
  cap_cut()
  cap_around(body("sub", "publishFromReplyText"), "publishSignal *\\(", "publishFromReplyText")
  cap_verdicts("contribution"); cap_verdicts("after"); cap_verdicts("aside")
}
function cap_cut(    b, st, n, i, t, cut) {
  b = body("sub", "contribution"); n = statements(b, st)
  cut = "truncate *\\([^;]*statement[^;]*, *STATEMENT_MAX_CHARS *\\)"
  if (b !~ cut) { report("cap-bypassed", "contribution does not cut its statement at STATEMENT_MAX_CHARS"); return }
  for (i = 1; i <= n; i++)
    if (st[i] ~ /(^|[ )])return / && word(without(st[i], "truncate *\\("), "statement"))
      report("cap-bypassed", "contribution returns the uncut statement: " st[i])
}
# No sink may receive what join made once every contribution(...) is taken out.
function cap_around(b, sink, where,    st, n, i, t, s) {
  n = statements(b, st)
  for (i = 1; i <= n; i++) {
    s = without(st[i], "(DiscussionSubscriber\\.)?contribution *\\(")
    flow(s, JOIN, t)
    if (s ~ sink && holds(s, JOIN, t)) report("cap-bypassed", where " publishes a joined text outside contribution: " st[i])
  }
}
function cap_verdicts(name) {
  cap_around(body("ver", name), "(^|[ )])return |verdict *\\(|new +Verdict *\\(", "SignalVerdicts." name)
  if (name == "contribution") cap_static()
}
function cap_static(    s, c, m, j) {
  s = without(CODE["ver"], "(DiscussionSubscriber\\.)?contribution *\\(")
  m = calls(s, "(verdict|new +Verdict) *\\(", c)
  for (j = 1; j <= m; j++)
    if (c[j] ~ JOIN) report("cap-bypassed", "SignalVerdicts publishes a joined text outside contribution: " c[j])
}

# --- not-neutralized
function neutralized() { kept_is_carried(); carried_cleans() }
function kept_is_carried(    st, n, i, safe, raw, c, m, j, s) {
  n = statements(body("chat", "keepSignalText"), st)
  for (i = 1; i <= n; i++) {
    flow(st[i], "TurnContribution\\.carried *\\(", safe)
    s = without(st[i], "TurnContribution\\.(carried|sameText) *\\(")
    flow(s, "reply\\.text\\(\\)", raw)
    m = calls(s, ADDS, c)
    for (j = 1; j <= m; j++)
      if (holds(c[j], "reply\\.text\\(\\)", raw) || !holds(c[j], "TurnContribution\\.carried *\\(", safe))
        report("not-neutralized", "keepSignalText keeps a text that did not come from TurnContribution.carried: " st[i])
  }
}
function carried_cleans() {
  cleans("THINK_BLOCK\\.matcher\\([^;]*replaceAll", "takes out reasoning blocks")
  cleans("CallManifest\\.defuseMarkers *\\(", "defuses the runtime's markers")
  cleans("replace(All)? *\\( *CallManifest\\.NO_CALL_PREFIX", "defuses the NO_CALL_PREFIX line")
}
# Every non-empty return of carried passes through what, directly or through a helper of the class.
function cleans(what, label,    st, n, i, t, seed, b) {
  seed = with_helpers(what); b = body("turn", "carried"); n = statements(b, st)
  if (b == "") report("not-neutralized", "TurnContribution has no carried")
  for (i = 1; i <= n; i++) {
    flow(st[i], seed, t)
    if (st[i] !~ /(^|[ )])return / || st[i] ~ /return ""$/) continue
    if (!holds(st[i], seed, t)) report("not-neutralized", "carried no longer " label ": " st[i])
  }
}
function with_helpers(what,    s, off, name, seed) {
  s = CODE["turn"]; seed = what; off = 0
  while (match(substr(s, off + 1), /String +[A-Za-z0-9_]+ *\(/)) {
    name = substr(s, off + RSTART, RLENGTH); off += RSTART + RLENGTH - 1
    sub(/^String +/, "", name); sub(/ *\($/, "", name)
    if (name != "carried" && body("turn", name) ~ what) seed = seed "|(^|[^A-Za-z0-9_.])" name " *\\("
  }
  return seed
}

# --- markers-read-from-carried-text
function markers(    st, n, i, t, c, m, j) {
  n = statements(body("sub", "publishFromReplyText"), st)
  for (i = 1; i <= n; i++) {
    flow(st[i], BESIDE, t)
    if (st[i] ~ /(NOTHING_TO_ADD|TOOL_GAP:)/ && holds(st[i], BESIDE, t))
      report("markers-read-from-carried-text", "publishFromReplyText tests a marker on a text holding beside: " st[i])
    m = calls(st[i], "statedConcern *\\(", c)
    for (j = 1; j <= m; j++)
      if (holds(c[j], BESIDE, t))
        report("markers-read-from-carried-text", "publishFromReplyText reads the concern opening from a text holding beside: " c[j])
  }
}

# --- nothing-beside-unchanged (the allowance: null with isEmpty, isBlank or a zero length)
function unchanged(    n, p, b, c) {
  n = methods("turn", "join")
  if (n != 1) { report("nothing-beside-unchanged", "TurnContribution has no single join"); return }
  split(PARAMS[1], p, ","); b = last_word(p[1]); c = last_word(p[2])
  if (!early_return(BODY[1], b, c))
    report("nothing-beside-unchanged", "join does not return the closing reply as it is when nothing stands beside it")
}
function last_word(s,    w, n) { n = split(trim(s), w, " "); return w[n] }
function early_return(s, b, c,    st, n, i, same, v) {
  n = statements(s, st)
  same = "^(" c "|" c " == null \\? \"\" : " c "|Objects\\.requireNonNullElse\\(" c ", \"\"\\))$"
  v["X"] = c
  for (i = 1; i <= n; i++) {
    if (st[i] ~ /(^|[ )])return /) return guarded_return(st[i], "", b, same, v)
    if (st[i] ~ /^if *\(/ && covers_nothing(st[i], b)) return guarded_return(st[i], st[i + 1], b, same, v)
    if (!alias(st[i], same, v)) return 0
  }
  return 0
}
# A statement before the guard may only name the closing reply as it is.
function alias(st, same, v,    at, lhs) {
  at = index(st, " = ")
  if (!at || !(substr(st, at + 3) ~ same)) return 0
  lhs = last_word(substr(st, 1, at - 1)); v[lhs] = lhs
  return 1
}
function covers_nothing(s, b) {
  if (s !~ (b " == null \\|\\| ")) return 0
  return s ~ (b "\\.(isEmpty|isBlank)\\(\\)|" b "(\\.strip\\(\\)|\\.trim\\(\\))?\\.length\\(\\) == 0") && s !~ /&&/
}
function guarded_return(st, next_st, b, same, v,    value) {
  if (!covers_nothing(st, b)) return 0
  if (match(st, /return [^?]*\? /)) { value = substr(st, RSTART + RLENGTH); sub(/ : .*/, "", value) }
  else if (match(st, /\) *return /)) value = substr(st, RSTART + RLENGTH)
  else { value = next_st; if (!sub(/^return /, "", value)) return 0 }
  return is_closing(trim(value), same, v)
}
function is_closing(value, same, v,    k) {
  if (value ~ same) return 1
  for (k in v) if (k != "X" && value == v[k]) return 1
  return 0
}

{
  path = $0; sub(/:.*/, "", path); sub(/^\.\//, "", path)
  key = path == CHAT ? "chat" : path == TURN ? "turn" : path == SUB ? "sub" : path == VER ? "ver" : ""
  if (key == "") next
  text = $0; sub(/^[^:]*:[0-9]+:/, "", text)
  text = clean(text); gsub(/[ \t]+/, " ", text); text = trim(text)
  LINES[key, ++COUNT[key]] = text
}

END {
  for (key in COUNT) {
    all = ""; chunk = ""
    for (i = 1; i <= COUNT[key]; i++) {
      chunk = chunk " " LINES[key, i]
      if (i % 50 == 0 || i == COUNT[key]) { all = all chunk; chunk = "" }
    }
    gsub(/ +/, " ", all); gsub(/ \./, ".", all); gsub(/\( /, "(", all); gsub(/ \)/, ")", all)
    CODE[key] = all
  }
  BARE = "(^|[^A-Za-z0-9_.])beside([^A-Za-z0-9_(]|$)"
  BESIDE = "\\.beside\\(\\)"
  JOIN = "TurnContribution\\.join *\\("
  ADDS = "signalTexts\\.(add|addAll|addFirst|addLast|set) *\\("
  reply_alone(); finding_keeps(); verdict_finding(); no_contribution()
  agree_words()
  text_kept()
  other_tools()
  cap()
  neutralized()
  markers()
  unchanged()
}
AWK
)"

# --- closing-reply-alone, agree-words-dropped, text-not-kept, other-tools-text, cap-bypassed, not-neutralized,
# --- markers-read-from-carried-text, nothing-beside-unchanged (judged together by the program above).
if ! code="$(arch_read_production_code)"; then
  arch_fail nothing-read "no production code to read"
  arch_done
fi
if ! findings="$(LC_ALL=C awk -v CHAT="${chat}" -v TURN="${turn}" -v SUB="${subscriber}" -v VER="${verdicts}" "${judge}" <<<"${code}")"; then
  arch_fail "awk could not judge the sources"
fi
while IFS=$'\t' read -r case_id message; do
  [ -z "${case_id}" ] || arch_fail "${case_id}" "${message}"
done <<<"${findings}"

# --- proving-tests-kept: a method of each name stands in the test sources; annotations are not judged.
tests="$(find . \( -name node_modules -o -name .git -o -path ./architecture -o -name build \) -prune -o \
  -type f -path '*/src/test/*' -name '*.java' -print0 |
  xargs -0 -r grep -hE 'void[[:space:]]+[A-Za-z0-9_]+[[:space:]]*\(' -- | grep -vE '^[[:space:]]*(//|\*|/\*)' || true)"
for t in theTextBesideTheSignalIsKeptApartFromTheClosingReply textBesideAnotherToolCallIsNotCarried \
  anAgreePostsTheCarriedTextThenTheClosingReplyThenTheFiles nothingBesideTheCallPostsWhatItPostedBefore \
  theCarriedTextIsCutByTheStatementsOneLimit carriedTextCannotPoseAsALineTheRuntimeWrites \
  carriedTextCannotForgeTheOpeningWords anEmptyClosingReplyIsNotRetriedWhenTheFindingWasWritten \
  aClosingReplyThatHoldsTheWholeCarriedTextIsPostedAlone anAgreesReasonIsInThePostedContribution; do
  grep -qE "void[[:space:]]+${t}[[:space:]]*\(" <<<"${tests}" || arch_fail proving-tests-kept "the test ${t} is gone"
done

arch_done
