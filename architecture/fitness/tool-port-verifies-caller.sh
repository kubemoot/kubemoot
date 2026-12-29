#!/usr/bin/env bash
# Rule: tool-port-verifies-caller
# ADL: NEVER [tool-port-verifies-caller] the tool gateway serves a tool-port request without verifying who sent it, or an install is rendered without what the check needs
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: the production-code reader, judged by awk and grep
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init tool-port-verifies-caller "${1:-}"

gateway=mcp-gateway/src/main
filter="${gateway}/java/kubemoot/ai/mcpgateway/config/CallerFilter.java"
registration="${gateway}/java/kubemoot/ai/mcpgateway/config/AdminPortConfig.java"
callers=operator/internal/controller/gateway_callers.go
token=operator/internal/controller/agent_gateway_token.go

# file_lines <path>: of the reader lines in CODE, those of one file, as written in it.
file_lines() {
  awk -v p="./$1:" 'index($0, p) == 1 { s = substr($0, length(p) + 1); sub(/^[0-9]+:/, "", s); print s }' <<<"${CODE}"
}

# go_body <name>: of the Go source on stdin, the lines of the named function or method.
go_body() {
  awk -v name="$1" '
    /^func / { inside = ($0 ~ ("^func (\\([^)]*\\) )?" name "\\(")) }
    inside { print; if ($0 ~ /^}/) inside = 0 }'
}

# check_condition <case> <file> <function>...: the named functions are there and consult neither the proxy, a
# NetworkPolicy nor the install mode.
check_condition() {
  local case="$1" file="$2" body name found
  shift 2
  for name in "$@"; do
    body="$(file_lines "${file}" | go_body "${name}" | sed -E 's|[[:space:]]//.*$||')"
    [ -n "${body}" ] || arch_fail "${case}" "${file} has no ${name} to check"
    found="$(grep -iE 'proxy|behind|networkpolic|netpol|installmode|demo|production' <<<"${body}" || true)"
    [ -z "${found}" ] || arch_fail "${case}" "${file}: ${name} depends on ${found//$'\n'/ }"
  done
}

# tool-port-verifies-caller/nothing-read: a named file is missing, and then no other case is judged.
missing=0
for file in "${filter}" "${registration}" "${callers}" "${token}"; do
  [ -f "${file}" ] || { arch_fail nothing-read "${file} is not in the tree"; missing=1; }
done
[ "${missing}" -eq 0 ] || arch_done
# tool-port-verifies-caller/comments-not-read: the reader drops comment lines.
CODE="$(arch_read_production_code '^')" || { arch_fail nothing-read "there is no program source"; arch_done; }

# tool-port-verifies-caller/open-path, with the allowance tool-port-verifies-caller/probes.
paths="$(file_lines "${filter}" | grep -oE '"/[^"]*"' | grep -vxE '"/"|"/actuator/health/?"|"/actuator/info"' || true)"
[ -z "${paths}" ] || arch_fail open-path "${filter} names a path besides the probes: ${paths//$'\n'/ }"

# tool-port-verifies-caller/switchable
switches="$( { file_lines "${filter}"; file_lines "${registration}"; } |
  grep -E '@(Conditional[A-Za-z]*|Profile)\b|setEnabled\(|setUrlPatterns\(|addUrlPatterns\(' || true)"
[ -z "${switches}" ] || arch_fail switchable "the caller filter can be turned off or narrowed: ${switches//$'\n'/ }"
registered="$(file_lines "${registration}" | grep -c 'new CallerFilter(' || true)"
[ "${registered}" -gt 0 ] || arch_fail switchable "${registration} does not register the caller filter"

# tool-port-verifies-caller/header-identity
header="$(grep -E "^\./${gateway}/" <<<"${CODE}" | grep -iE 'x-kubemoot-caller|CALLER_HEADER|callerHeader' || true)"
[ -z "${header}" ] || arch_fail header-identity "the gateway reads the caller header: ${header//$'\n'/ }"

# tool-port-verifies-caller/conditional-list
check_condition conditional-list "${callers}" applyCallerScope syncCallerList

# tool-port-verifies-caller/conditional-token
check_condition conditional-token "${token}" toolTokenWanted

arch_done
