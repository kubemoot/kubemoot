#!/usr/bin/env bash
# Rule: placement-client-calls-served-routes
# ADL: NEVER [placement-client-calls-served-routes] a client of the placement service calls a route the service does not serve, or serves with another method, so the call fails on every use and is only noticed in a log
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: arch_read_production_code for the Go and Java sources, awk to read the routes, calls and declared route constants of the clients and the annotations of PlacementResource, and jq over the contract file.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init placement-client-calls-served-routes "${1:-}"

contract=placement-core/contract/placement-v1.openapi.json
resource=placement-service/src/main/java/ai/kubemoot/placement/PlacementResource.java
sidecar_dir=agent-sidecar/internal/placement
runtime_clients="agent-runtime/src/main/java/ai/kubemoot/agent/modelserver/RemoteCallPlanner.java agent-runtime/src/main/java/ai/kubemoot/agent/modelserver/RemoteCapacitySignal.java"
runtime_root_file=agent-runtime/src/main/java/ai/kubemoot/agent/modelserver/PlacementClient.java

# The awk program that reads one client: its declared route constants and the calls it sends. Each fact is one line,
# CONST<TAB>name<TAB>route or CALL<TAB>METHOD<TAB>route, the route relative to the API root and a parameter written {}.
# A route is the concatenation of the string literals and the constants of an expression; any other term is a parameter.
facts_awk="$(
  cat <<'AWK'
function trim(s) { sub(/^[ \t]+/, "", s); sub(/[ \t]+$/, "", s); return s }
function lit(t,   i, c, out) {
  out = ""
  for (i = 2; i <= length(t); i++) {
    c = substr(t, i, 1)
    if (c == "\\") { i++; out = out substr(t, i, 1); continue }
    if (c == "\"") break
    out = out c
  }
  return out
}
# split_top: the pieces of s between top-level separators, outside strings and brackets.
function split_top(s, sep, arr,   n, i, c, depth, instr, cur) {
  n = 0; cur = ""; depth = 0; instr = 0
  for (i = 1; i <= length(s); i++) {
    c = substr(s, i, 1)
    if (instr) {
      cur = cur c
      if (c == "\\") { i++; cur = cur substr(s, i, 1) } else if (c == "\"") instr = 0
      continue
    }
    if (c == "\"") { instr = 1; cur = cur c; continue }
    if (c == "(" || c == "[" || c == "{") depth++
    else if (c == ")" || c == "]" || c == "}") depth--
    if (c == sep && depth == 0) { arr[++n] = cur; cur = ""; continue }
    cur = cur c
  }
  arr[++n] = cur
  return n
}
# close_of: the index of the bracket that closes the one at index open.
function close_of(s, open,   i, c, depth, instr) {
  depth = 0; instr = 0
  for (i = open; i <= length(s); i++) {
    c = substr(s, i, 1)
    if (instr) {
      if (c == "\\") i++; else if (c == "\"") instr = 0
      continue
    }
    if (c == "\"") instr = 1
    else if (c == "(") depth++
    else if (c == ")") { depth--; if (depth == 0) return i }
  }
  return 0
}
function lookup(t,   name) {
  name = t
  sub(/^.*\./, "", name)
  if (name in sym) return sym[name]
  return "{}"
}
function term(t,   inner, a, v) {
  if (substr(t, 1, 1) == "\"") return lit(t)
  if (substr(t, 1, 1) == "(" && substr(t, length(t), 1) == ")") return ev(substr(t, 2, length(t) - 2))
  if (t ~ /^fmt\.Sprintf\(/) {
    inner = substr(t, 13, length(t) - 13)
    split_top(inner, ",", a)
    v = ev(trim(a[1]))
    gsub(/%[sdv]/, "{}", v)
    return v
  }
  if (t ~ /^[A-Za-z_][A-Za-z0-9_.]*\(\)$/) { sub(/\(\)$/, "", t); return lookup(t "()") }
  if (t ~ /^[A-Za-z_][A-Za-z0-9_.]*$/) return lookup(t)
  return "{}"
}
function ev(e,   parts, n, i, out) {
  n = split_top(e, "+", parts); out = ""
  for (i = 1; i <= n; i++) out = out term(trim(parts[i]))
  return out
}
function norm(r) {
  sub(/\?.*$/, "", r)
  gsub(/%[sdv]/, "{}", r)
  gsub(/\{[^}]*\}/, "{}", r)
  while (r ~ /\{\}\{\}/) sub(/\{\}\{\}/, "{}", r)
  if (r ~ /^placement\/v1/) r = "/" r
  return r
}
function param_index(params, want,   ps, n, i, w) {
  n = split(params, ps, ",")
  for (i = 1; i <= n; i++) {
    split(trim(ps[i]), w, /[ \t]+/)
    if (w[length(w)] == want || (lang == "go" && w[1] == want)) return i
  }
  return 0
}
function go_helper(line,   s, name, rest, seg, q, idx) {
  if (line ~ /^func /) {
    s = line
    sub(/^func[ \t]+(\([^)]*\)[ \t]*)?/, "", s)
    if (match(s, /^[A-Za-z_][A-Za-z0-9_]*\(/)) {
      curfn = substr(s, 1, RLENGTH - 1); rest = substr(s, RLENGTH + 1); sub(/\).*$/, "", rest); curparams = rest
    }
    return
  }
  if (curfn != "" && match(line, /\.do\([^,]*,[ \t]*http\.Method[A-Za-z]+[ \t]*,[ \t]*[A-Za-z_][A-Za-z0-9_]*/)) {
    seg = substr(line, RSTART, RLENGTH); split(seg, q, ",")
    idx = param_index(curparams, trim(q[3]))
    if (idx > 0) { sub(/.*Method/, "", q[2]); hm[curfn] = toupper(trim(q[2])); hi[curfn] = idx }
  }
}
function java_helper(line,   s, name, rest, idx, seg, m, p) {
  if (line ~ /^[ \t]*([A-Za-z<>?,.@]+(\[\])?[ \t]+)+[A-Za-z_][A-Za-z0-9_]*[ \t]*\([^)]*\)[^;=]*\{[ \t]*$/) {
    s = line
    sub(/^[ \t]*([A-Za-z<>?,.@]+(\[\])?[ \t]+)+/, "", s)
    match(s, /^[A-Za-z_][A-Za-z0-9_]*/)
    name = substr(s, 1, RLENGTH)
    if (name == "if" || name == "for" || name == "while" || name == "switch" || name == "catch" || name == "synchronized" || name == "return") { curfn = ""; return }
    rest = substr(s, RLENGTH + 1); sub(/^[ \t]*\(/, "", rest); sub(/\).*$/, "", rest)
    curfn = name; curparams = rest
    return
  }
  if (curfn != "" && match(line, /\.(get|post|delete|postAsync)\([ \t]*[A-Za-z_][A-Za-z0-9_]*/)) {
    seg = substr(line, RSTART + 1, RLENGTH - 1)
    m = seg; sub(/\(.*/, "", m)
    p = seg; sub(/^[^(]*\([ \t]*/, "", p)
    idx = param_index(curparams, p)
    if (idx > 0) { hm[curfn] = (m == "get" ? "GET" : (m == "delete" ? "DELETE" : "POST")); hi[curfn] = idx }
  }
}
function define_symbol(st,   seg, name, rhs) {
  if (lang == "go") {
    if (match(st, /^[ \t]*(const[ \t]+|var[ \t]+)?[A-Za-z_][A-Za-z0-9_]*[ \t]*(string[ \t]*)?:?=[^=]/)) {
      seg = substr(st, RSTART, RLENGTH); rhs = substr(st, RSTART + RLENGTH - 1)
      sub(/^[ \t]*(const[ \t]+|var[ \t]+)?/, "", seg); match(seg, /^[A-Za-z_][A-Za-z0-9_]*/)
      sym[substr(seg, 1, RLENGTH)] = ev(trim(rhs))
    }
    return
  }
  if (match(st, /(^|[^A-Za-z0-9_])String[ \t]+[A-Za-z_][A-Za-z0-9_]*[ \t]*=[^=]/)) {
    seg = substr(st, RSTART, RLENGTH); rhs = substr(st, RSTART + RLENGTH - 1)
    sub(/^.*String[ \t]+/, "", seg); match(seg, /^[A-Za-z_][A-Za-z0-9_]*/)
    sym[substr(seg, 1, RLENGTH)] = ev(trim(rhs))
  }
  if (match(st, /[A-Za-z_][A-Za-z0-9_]*\(\)[ \t]*\{[ \t]*return[ \t]+/)) {
    seg = substr(st, RSTART, RLENGTH); rhs = substr(st, RSTART + RLENGTH)
    match(seg, /^[A-Za-z_][A-Za-z0-9_]*/)
    sym[substr(seg, 1, RLENGTH) "()"] = ev(trim(rhs))
  }
}
function emit_constants(   k, v) {
  for (k in sym) {
    v = norm(sym[k])
    if (v !~ /^\/placement\/v1/ || v == "/placement/v1" || v ~ /\/$/) continue
    sub(/^\/placement\/v1/, "", v)
    print "CONST\t" k "\t" v
  }
}
function call_method(name, prevc, args, n,   m) {
  if (lang == "go" && name == "do" && prevc == ".") {
    m = args[2]
    if (match(m, /Method[A-Z][a-z]+/)) return toupper(substr(m, RSTART + 6, RLENGTH - 6))
    m = trim(m)
    if (m ~ /^"[A-Za-z]+"$/) return toupper(lit(m))
    return "-"
  }
  return ""
}
function builtin(name, prevc) {
  if (lang != "java" || prevc != ".") return ""
  if (name == "get") return "GET"
  if (name == "delete") return "DELETE"
  if (name == "post" || name == "postAsync") return "POST"
  return ""
}
function handle(name, prevc, open,   cl, args, n, meth, idx, route) {
  meth = builtin(name, prevc); idx = 1
  if (lang == "go" && name == "do" && prevc == ".") { meth = "go-do"; idx = 3 }
  if (meth == "" && (name in hm)) { meth = hm[name]; idx = hi[name] }
  if (meth == "") return
  cl = close_of(J, open)
  if (cl == 0) return
  n = split_top(substr(J, open + 1, cl - open - 1), ",", args)
  if (meth == "go-do") meth = call_method(name, prevc, args, n)
  route = norm(ev(trim(args[idx])))
  if (route !~ /^\/placement\/v1\//) return
  sub(/^\/placement\/v1/, "", route)
  print "CALL\t" (meth == "" ? "-" : meth) "\t" route
}
BEGIN { if (seedname != "") sym[seedname] = seedval }
{
  line = $0
  if (match(line, /[ \t]\/\/[^"]*$/)) line = substr(line, 1, RSTART - 1)
  lines[++nl] = line
  J = J " " line
  if (lang == "go") go_helper(line); else java_helper(line)
}
END {
  if (lang == "go") { for (i = 1; i <= nl; i++) stmts[i] = lines[i]; ns = nl } else ns = split(J, stmts, ";")
  for (pass = 1; pass <= 3; pass++) for (i = 1; i <= ns; i++) define_symbol(stmts[i])
  emit_constants()
  off = 0; rest = J
  while (match(rest, /[A-Za-z_][A-Za-z0-9_]*[ \t]*\(/)) {
    name = substr(rest, RSTART, RLENGTH); sub(/[ \t]*\($/, "", name)
    start = off + RSTART; open = off + RSTART + RLENGTH - 1
    handle(name, (start > 1 ? substr(J, start - 1, 1) : ""), open)
    off = open; rest = substr(J, off + 1)
  }
}
AWK
)"

# The service's routes: a verb annotation and a path annotation, taken at the method that carries them.
service_awk="$(
  cat <<'AWK'
function strip(p) { sub(/^\/placement\/v1/, "", p); gsub(/\{[^}]*\}/, "{}", p); return p }
{
  line = $0
  if (match(line, /@(GET|POST|PUT|DELETE|PATCH)([^A-Za-z]|$)/)) { verb = substr(line, RSTART + 1, RLENGTH - 1); sub(/[^A-Z]+$/, "", verb) }
  if (match(line, /@Path\("[^"]*"\)/)) { p = substr(line, RSTART + 7, RLENGTH - 9) }
  if (line ~ /(^|[ \t])class[ \t]+[A-Za-z_]/) { root = p; p = ""; verb = ""; next }
  gsub(/@[A-Za-z]+\("[^"]*"\)/, "", line)
  gsub(/@[A-Za-z]+/, "", line)
  if (verb != "" && line ~ /[A-Za-z_]\(/) { print verb " " strip(root p); verb = ""; p = "" }
}
AWK
)"

# source_lines <path>: the text of one production file, without the ./path:line: prefix. Test files and comment lines never reach it.
source_lines() { awk -F: -v p="./$1" '$1 == p { sub(/^[^:]*:[0-9]+:/, ""); print }' <<<"${code}"; }

# dir_lines <dir> <suffix>: the text of every production file of a directory with the suffix, in path order.
dir_lines() { awk -F: -v d="./$1/" -v s="$2" 'index($1, d) == 1 && substr($1, length($1) - length(s) + 1) == s { sub(/^[^:]*:[0-9]+:/, ""); print }' <<<"${code}"; }

has_line() { grep -qxF -- "$2" <<<"$1"; }
has_path() { awk -v p="$2" '$2 == p { f = 1 } END { exit !f }' <<<"$1"; }

# client_facts <lang> <seed name> <seed value>, the text of a client on stdin: its facts, one per line, sorted and unique.
client_facts() {
  awk -v lang="$1" -v seedname="${2:-}" -v seedval="${3:-}" "${facts_awk}" | LC_ALL=C sort -u
}

judge_const() {
  has_path "${contract_set}" "$3" ||
    arch_fail unserved-route "$1 declares the route constant $2 as ${api_root}$3, which the contract does not list"
}

judge_call() {
  if ! has_path "${contract_set}" "$3"; then
    arch_fail unserved-route "$1 calls ${api_root}$3, which the contract does not list"
  elif [[ "$2" != "-" ]] && ! has_line "${contract_set}" "$2 $3"; then
    arch_fail method-not-served "$1 sends $2 ${api_root}$3, and the contract lists that route with another method"
  fi
}

# judge_facts <label>, facts on stdin.
judge_facts() {
  local kind a b
  while IFS=$'\t' read -r kind a b; do
    case "${kind}" in
      CONST) judge_const "$1" "${a}" "${b}" ;;
      CALL) judge_call "$1" "${a}" "${b}" ;;
      *) ;;
    esac
  done
}

# compare_sets <label of the list to read> <list> <the other list> <case> <message tail>: each line of the first that the second lacks.
compare_sets() {
  local line
  while IFS= read -r line; do
    [[ -n "${line}" ]] && ! has_line "$3" "${line}" && arch_fail "$4" "$1 lists ${line}, $5"
  done <<<"$2"
}

# nothing-read: the contract file is the one thing every other case compares with; without it the other cases are not judged.
if [[ ! -s "${contract}" ]]; then
  arch_fail nothing-read "${contract} is not in the tree, so nothing was checked"
  arch_done
fi
api_root="$(jq -r '.servers[0].url // "/placement/v1"' "${contract}" 2>/dev/null)"
contract_set="$(jq -r '.paths | to_entries[] | .key as $p | .value | keys[] | select(IN("get", "post", "put", "delete", "patch", "head", "options")) | (ascii_upcase + " " + $p)' "${contract}" 2>/dev/null |
  sed -E "s#^([A-Z]+ )${api_root}#\\1#; s#\\{[^}]*\\}#{}#g")"
if [[ -z "${contract_set}" ]]; then
  arch_fail nothing-read "${contract} lists no route (or is not readable JSON), so nothing was checked"
  arch_done
fi

code="$(arch_read_production_code . || true)"

# contract-lacks-service-route and contract-lists-unserved-route: the contract and PlacementResource list the same routes and methods.
service_set="$(source_lines "${resource}" | awk "${service_awk}" | LC_ALL=C sort -u)"
compare_sets "${resource}" "${service_set}" "${contract_set}" contract-lacks-service-route "which the contract file does not list"
compare_sets "${contract}" "${contract_set}" "${service_set}" contract-lists-unserved-route "which ${resource} does not serve"

# unserved-route and method-not-served, for the sidecar's client: every call and every declared route constant is judged whole.
# thread-id-in-path: a route built from the API root, threads, an id and plan has a parameter where the id is, and matches the contract's route.
# prefix-judged-whole: a constant that is only a prefix ending in a slash is not a route; the call that appends to it is judged whole.
# helper-fixes-method: a helper whose body always posts sends POST, so a call of it is judged with POST.
# comments-not-read and tests-not-read: the reader drops comment lines and test files, so neither is ever a call.
dir_lines "${sidecar_dir}" .go | client_facts go | judge_facts "${sidecar_dir}"

# The same for the agent runtime's clients, each read alone: its constants are its own.
root_seed="$(source_lines "${runtime_root_file}" | sed -nE 's/.*API_ROOT *= *"([^"]*)".*/\1/p' | head -n 1)"
for f in ${runtime_clients}; do
  source_lines "${f}" | client_facts java API_ROOT "${root_seed:-${api_root}}" | judge_facts "${f}"
done

arch_done
