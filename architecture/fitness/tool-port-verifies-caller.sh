#!/usr/bin/env bash
# Rule: tool-port-verifies-caller
# ADL: NEVER [tool-port-verifies-caller] the tool gateway serves a tool-port request without verifying who sent it, or an install is rendered without what the check needs
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: the production-code reader, judged by awk, sed and grep
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init tool-port-verifies-caller "${1:-}"

gateway=mcp-gateway/src/main
package="${gateway}/java/kubemoot/ai/mcpgateway"
filter="${package}/config/CallerFilter.java"
registration="${package}/config/AdminPortConfig.java"
admission="${package}/service/CallerScopes.java"
wiring="${package}/authz/AuthzConfig.java"
controller=operator/internal/controller
callers="${controller}/gateway_callers.go"
token="${controller}/agent_gateway_token.go"
reconciler="${controller}/mcpgateway_controller.go"
agent_builder="${controller}/agent_controller.go"
harness_builder="${controller}/agent_harness.go"

# What a decision about the callers list or the token must not consult.
install='proxy|behind|toolauthz|networkpolic|netpol|install_?mode|demo|production'

# file_lines <path>: of the reader lines in CODE, those of one file, as written in it, trailing comments removed.
file_lines() {
  awk -v p="./$1:" 'index($0, p) == 1 { s = substr($0, length(p) + 1); sub(/^[0-9]+:/, "", s); print s }' <<<"${CODE}" |
    sed -E 's|[[:space:]]//.*$||'
}

# block <start-regex>: of the source on stdin, from the first match of the regex to the brace that closes it.
block() {
  START="$1" awk '
    !on && !done && match($0, ENVIRON["START"]) { on = 1; $0 = substr($0, RSTART) }
    on {
      print
      opened += gsub(/\{/, "{"); closed += gsub(/\}/, "}")
      if (opened > 0 && closed >= opened) { on = 0; done = 1 }
    }'
}

# go_body <name>: of the Go source on stdin, the lines of the named function or method.
go_body() {
  awk -v name="$1" '
    /^func / { inside = ($0 ~ ("^func (\\([^)]*\\) )?" name "\\(")) }
    inside { print; if ($0 ~ /^}/) inside = 0 }'
}

# check_consults <case> <file> <function>...: the named functions are there and consult neither the proxy, a
# NetworkPolicy nor the install mode.
check_consults() {
  local case="$1" file="$2" body name found
  shift 2
  for name in "$@"; do
    body="$(file_lines "${file}" | go_body "${name}")"
    [ -n "${body}" ] || arch_fail "${case}" "${file} has no ${name} to check"
    found="$(grep -iE "${install}" <<<"${body}" || true)"
    [ -z "${found}" ] || arch_fail "${case}" "${file}: ${name} depends on ${found//$'\n'/ }"
  done
}

# check_called <file> <caller> <callee>: the caller calls the callee on a line of its own statements (one tab).
check_called() {
  local body count
  body="$(file_lines "$1" | go_body "$2")"
  count="$(grep -cE "^"$'\t'"[^[:space:]].*\b$3\(" <<<"${body}" || true)"
  [ "${count}" -gt 0 ] || arch_fail conditional-list "$1: $2 does not call $3 as one of its own statements"
}

# path_matching: the body of shouldNotFilter, the allowed matches of the request path replaced by @.
path_matching() {
  file_lines "${filter}" | block 'boolean[[:space:]]+shouldNotFilter[[:space:]]*\(' | tail -n +2 |
    sed -E 's#\.equals\((HEALTH|INFO|"/actuator/health/?"|"/actuator/info")\)#@#g; s#\.startsWith\(HEALTH \+ "/"\)#@#g'
}

# other_matching <body>: what in that body matches or exempts a path in any other way.
other_matching() {
  grep -oE '[A-Za-z_][A-Za-z0-9_]*[[:space:]]*\(' <<<"$1" | grep -vxE '(if|normalize|getRequestURI|getServletPath)[[:space:]]*\('
  grep -E '![^=]|!$|==[[:space:]]*[^n[:space:]]' <<<"$1"
  if [ "$(grep -cE 'if[[:space:]]*\(.*@' <<<"$1")" -eq 0 ]; then grep -E 'return[[:space:]]+true' <<<"$1"; fi
}

# bean_of_filter: of the registration file, the class annotations and the member that builds the caller filter.
bean_of_filter() {
  file_lines "${registration}" | awk '
    !header_done { print; if ($0 ~ /(^|[[:space:]])class[[:space:]]/) header_done = 1; next }
    { member = member $0 "\n" }
    /^    }/ { if (member ~ /new CallerFilter\(/) printf "%s", member; member = "" }'
}

# switches_in <registration-member>: what makes the filter conditional, disabled or limited to some paths.
switches_in() {
  { file_lines "${filter}"; file_lines "${wiring}"; printf '%s\n' "$1"; } |
    grep -E '@([a-z]+\.)*(Conditional[A-Za-z]*|Profile)\b|getProperty\(|getenv\(|acceptsProfiles\('
  grep -E 'setEnabled\(|UrlPatterns|ServletNames|ServletRegistrationBeans|@Value|\bif[[:space:]]*\(| \? |\bswitch\b' <<<"$1"
  file_lines "${filter}" | grep -E '@Value|@WebFilter|UrlPatterns'
  file_lines "${wiring}" | grep -E '\bif[[:space:]]*\(| \? |\bswitch\b'
}

# unreturned_catches: of the Java source on stdin, each catch of a Refusal whose block has no return statement
# of its own (at the block's own depth, not under an if, an else or a loop).
unreturned_catches() {
  awk '
    { line = $0; gsub(/"(\\.|[^"\\])*"/, "\"\"", line); gsub(/\047(\\.|[^\047\\])*\047/, "0", line); code = code line " " }
    END {
      while (match(code, /catch[[:space:]]*\([^)]*Refusal[^)]*\)/)) {
        head = substr(code, RSTART, RLENGTH)
        code = substr(code, RSTART + RLENGTH)
        depth = 0; own = 0; stmt = ""
        for (i = 1; i <= length(code); i++) {
          c = substr(code, i, 1)
          if (c == ";" && depth == 1 && stmt ~ /^[[:space:]]*return([^A-Za-z0-9_]|$)/) own = 1
          if (c == "{") depth++
          if (c == "}" && --depth == 0) break
          if (c == "{" || c == "}" || c == ";") stmt = ""; else stmt = stmt c
        }
        if (!own) print head
      }
    }'
}

# list_branches: of a Go function on stdin, each if, switch or for other than an if whose body only returns and
# whose condition tests nothing but isKubemootGateway, the number of containers or an error.
list_branches() {
  awk '
    function allowed(head,    cond, terms, n, i, t) {
      if (head !~ /^\t+if .*\{$/) return 0
      cond = head; sub(/^\t+if /, "", cond); sub(/[[:space:]]*\{$/, "", cond); sub(/^.*;[[:space:]]*/, "", cond)
      n = split(cond, terms, /\|\||&&/)
      for (i = 1; i <= n; i++) {
        t = terms[i]; gsub(/^[[:space:]]*!?|[[:space:]]+$/, "", t)
        if (t !~ /^isKubemootGateway\([A-Za-z]+\)$/ && t !~ /^len\([A-Za-z0-9_.]*Containers\) (==|!=|<|<=|>|>=) [0-9]+$/ &&
            t !~ /^[A-Za-z]*[Ee]rr (==|!=) nil$/ && t !~ /^[A-Za-z]*[Ee]rrors\.Is[A-Za-z]*\([A-Za-z]*[Ee]rr(, [A-Za-z.]+)?\)$/) return 0
      }
      return 1
    }
    function body_line(s) {
      if (s == indent "}") { if (!returns) print head; body = 0; return 1 }
      if (s ~ ("^" indent "\treturn( |$)")) { returns++; return 1 }
      if (returns && s ~ ("^" indent "\t(\t|[)}])")) return 1
      print head; body = 0; return 0
    }
    { s = $0; gsub(/"(\\.|[^"\\])*"/, "\"\"", s); gsub(/`[^`]*`/, "``", s); sub(/[[:space:]]+$/, "", s) }
    body && body_line(s) { next }
    joining { sub(/^[[:space:]]+/, "", s); s = head " " s; joining = 0 }
    s !~ /(^|[^A-Za-z0-9_.])(if|switch|for)([^A-Za-z0-9_]|$)/ { next }
    s ~ /(&&|\|\|)$/ { head = s; joining = 1; next }
    !allowed(s) { print s; next }
    { head = s; match(s, /^\t+/); indent = substr(s, 1, RLENGTH); body = 1; returns = 0 }
    END { if (joining || (body && !returns)) print head }'
}

# token_conditions <file>: for each line that gives the token, the nearest if above it in its function (or
# "none"), then every if, for or switch around that if, other than one on the ok of r.toolRouteOf.
token_conditions() {
  file_lines "$1" | awk '
    function around(    i) {
      print (last == "" ? "none" : last)
      for (i = 1; i <= n; i++)
        if (depth[i] < at && open[i] !~ /^\t*if [A-Za-z_]+, ok := r\.toolRouteOf\(.*\); ok \{$/ &&
            !(routed && open[i] ~ /^\t*if ok \{$/)) print open[i]
    }
    function leave(d) { while (n > 0 && depth[n] >= d) n-- }
    { match($0, /^\t*/); d = RLENGTH }
    /^func / { last = "none"; n = 0; at = 0; routed = 0 }
    /^\t*}/ && !/^\t*} else \{/ { leave(d) }
    /^\t*[A-Za-z_]+, ok :?= r\.toolRouteOf\(/ { routed = 1 }
    /toolGatewayTokenWiring\(|Name:[[:space:]]*envToolGatewayTokenFile|Tools\.TokenFile[[:space:]]*=[^=]/ { around() }
    /^\t*(} else )?(if|for|switch)[ {]/ { n++; depth[n] = d; open[n] = $0 }
    /^\t*(} else )?if / { last = $0; at = d }'
}

# tool-port-verifies-caller/nothing-read: a named file is missing, and then no other case is judged.
missing=0
for file in "${filter}" "${registration}" "${admission}" "${wiring}" "${callers}" "${token}" "${reconciler}" \
  "${agent_builder}" "${harness_builder}"; do
  [ -f "${file}" ] || { arch_fail nothing-read "${file} is not in the tree"; missing=1; }
done
[ "${missing}" -eq 0 ] || arch_done
# tool-port-verifies-caller/comments-not-read: the reader drops comment lines.
CODE="$(arch_read_production_code '^')" || { arch_fail nothing-read "there is no program source"; arch_done; }

# tool-port-verifies-caller/open-path, with the allowance tool-port-verifies-caller/probes.
paths="$(file_lines "${filter}" | grep -oE '"/[^"]*"' | grep -vxE '"/"|"/actuator/health/?"|"/actuator/info"' || true)"
[ -z "${paths}" ] || arch_fail open-path "${filter} names a path besides the probes: ${paths//$'\n'/ }"
other="$(other_matching "$(path_matching)")"
[ -z "${other}" ] || arch_fail open-path "${filter}: shouldNotFilter matches in another way: ${other//$'\n'/ }"

# tool-port-verifies-caller/switchable
registered="$(bean_of_filter)"
if [ "$(grep -c '@Bean' <<<"${registered}")" -eq 0 ] || [ "$(grep -c 'new CallerFilter(' <<<"${registered}")" -eq 0 ]; then
  arch_fail switchable "${registration} does not register the caller filter as a bean"
fi
switches="$(switches_in "${registered}")"
[ -z "${switches}" ] || arch_fail switchable "the caller filter can be turned off or narrowed: ${switches//$'\n'/ }"

# tool-port-verifies-caller/header-identity
header="$(grep -E "^\./${gateway}/" <<<"${CODE}" | grep -iF 'x-kubemoot-caller' || true)"
[ -z "${header}" ] || arch_fail header-identity "the gateway reads the caller header: ${header//$'\n'/ }"

# tool-port-verifies-caller/admits-unverified
filtering="$(file_lines "${filter}" | block 'void[[:space:]]+doFilterInternal[[:space:]]*\(')"
[ "$(grep -cE '\bcallers\.admit\(' <<<"${filtering}")" -gt 0 ] ||
  arch_fail admits-unverified "${filter}: doFilterInternal does not call callers.admit"
admitting="$(file_lines "${admission}" | block 'Caller[[:space:]]+admit[[:space:]]*\(')"
[ "$(grep -cE '\bverifier\.verify\(' <<<"${admitting}")" -gt 0 ] ||
  arch_fail admits-unverified "${admission}: admit does not call verifier.verify"

# tool-port-verifies-caller/continues-after-refusal
unreturned="$(unreturned_catches <<<"${filtering}")"
[ -z "${unreturned}" ] ||
  arch_fail continues-after-refusal "${filter}: a block that catches a Refusal has no return of its own: ${unreturned//$'\n'/ }"

# tool-port-verifies-caller/conditional-list
check_consults conditional-list "${callers}" applyCallerScope syncCallerList
check_called "${reconciler}" syncCallers syncCallerList
check_called "${reconciler}" addAccessToDeployment applyCallerScope
for name in applyCallerScope syncCallerList; do
  branches="$(file_lines "${callers}" | go_body "${name}" | list_branches)"
  [ -z "${branches}" ] || arch_fail conditional-list "${callers}: ${name} branches on: ${branches//$'\n'/ }"
done

# tool-port-verifies-caller/conditional-token
check_consults conditional-token "${token}" toolTokenWanted
given=0
for file in "${agent_builder}" "${harness_builder}"; do
  conditions="$(token_conditions "${file}")"
  [ -n "${conditions}" ] || continue
  given=1
  other="$(grep -vE $'^\t*if (r\\.toolTokenWanted\\([^()]*\\)|route\\.kubemoot) \\{$' <<<"${conditions}" || true)"
  [ -z "${other}" ] || arch_fail conditional-token "${file} gives the token under: ${other//$'\n'/ }"
done
[ "${given}" -eq 1 ] || arch_fail conditional-token "neither pod builder gives an agent the token"

arch_done
