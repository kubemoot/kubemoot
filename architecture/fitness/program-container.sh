#!/usr/bin/env bash
# Rule: program-container
# ADL: NEVER [program-container] the container that runs agent-written programs reaches what the server holds, or a container of its pod asks for more privilege
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: the production-code reader, judged by awk and grep over the five builders
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init program-container "${1:-}"

program_builder=operator/internal/controller/mcpserver_isolated_execution.go
pod_builder=operator/internal/controller/mcpserver_controller.go
egress_builder=operator/internal/controller/mcpserver_isolated_egress.go
policy_builder=operator/internal/controller/netpol_workloads.go
server_start="code-sandbox/cmd/code-sandbox/split.go"

# code_of <path>: of the reader lines on stdin, those of one file, without the comment at the end of a line
# (allowance program-container/comment; the reader already dropped the comment lines).
code_of() {
  awk -v p="./$1:" '
    function uncommented(s,    i, c, q) {
      for (i = 1; i <= length(s); i++) {
        c = substr(s, i, 1)
        if (q != "") {
          if (c == "\\" && q != "`") i++
          else if (c == q) q = ""
        } else if (c == "\"" || c == "`" || c == "\047") q = c
        else if (substr(s, i, 2) == "//") return substr(s, 1, i - 1)
        else if (substr(s, i, 2) == "/*" && index(substr(s, i + 2), "*/")) i += index(substr(s, i + 2), "*/") + 2
      }
      return s
    }
    index($0, p) == 1 { s = substr($0, length(p) + 1); sub(/^[0-9]+:/, "", s); print uncommented(s) }'
}

# set_to_true <field regex>: of the Go code on stdin, the lines that set one of the fields to true, written out,
# through a pointer helper, or by a name the file gives the value true.
set_to_true() {
  awk -v fields="$1" '
    BEGIN { yes = "(true|(boolPtr|ptr\\.To|pointer\\.Bool)(\\[bool\\])?\\(true\\))" }
    {
      line[NR] = $0
      if (match($0, "[A-Za-z_][A-Za-z0-9_]*([ \t]+bool)?[ \t]*:?=[ \t]*" yes)) {
        name = substr($0, RSTART, RLENGTH)
        sub(/[ \t:=].*/, "", name)
        named[name] = 1
      }
    }
    END {
      for (i = 1; i <= NR; i++) {
        if (line[i] ~ ("(^|[^A-Za-z0-9_])(" fields ")[ \t]*[:=][ \t]*" yes "([^A-Za-z0-9_]|$)")) { print line[i]; continue }
        for (n in named)
          if (line[i] ~ ("(^|[^A-Za-z0-9_])(" fields ")[ \t]*[:=][ \t]*&?" n "([^A-Za-z0-9_(.]|$)")) { print line[i]; break }
      }
    }'
}

# report <case> <file> <what> <matching lines>: one finding for each line.
report() {
  local line
  while IFS= read -r line; do
    line="${line#"${line%%[![:space:]]*}"}"
    [ -z "${line}" ] || arch_fail "$1" "$2 $3: ${line}"
  done <<<"$4"
}

# check_privilege <file> <code>: the cases that both builders are judged by.
check_privilege() {
  # program-container/added-capability
  report added-capability "$1" "adds a capability" \
    "$(grep -E '(^|[^A-Za-z0-9_])Add:([^=]|$)|Capabilities\.Add([^A-Za-z0-9_]|$)' <<<"$2")"
  report added-capability "$1" "asks for privilege" "$(set_to_true 'Privileged|AllowPrivilegeEscalation' <<<"$2")"
  # program-container/unconfined
  report unconfined "$1" "gives an Unconfined profile" \
    "$(grep -E "ProfileTypeUnconfined|[\"\`/][Uu]nconfined[\"\`]" <<<"$2")"
  # program-container/shared-namespace
  report shared-namespace "$1" "shares a process list or a node namespace" \
    "$(set_to_true 'ShareProcessNamespace|HostPID|HostIPC|HostNetwork' <<<"$2")"
}

# function_of <name>: of the Go code on stdin, the plain function of that name.
function_of() {
  awk -v head="^func $1[(]" '$0 ~ head { on = 1 } on { print } on && /^}/ { exit }'
}

# early_returns: of the egress function on stdin, the returns outside the one block that may return early,
# the one taken when spec.isolatedExecution is nil. A return that ends the function is not early.
early_returns() {
  awk '
    /^\tif [A-Za-z_][A-Za-z0-9_]*\.Spec\.IsolatedExecution == nil \{[ \t]*$/ { unset_block = 1; next }
    /^\t}/ { unset_block = 0 }
    /^}/ { pending = ""; next }
    pending != "" { print pending; pending = "" }
    !unset_block && /(^|[^A-Za-z0-9_."])return([^A-Za-z0-9_"]|$)/ { pending = $0 }'
}

# gives_rules: succeeds when the egress function on stdin assigns the workload's rules on every path that
# reaches its end: at its top level, or where it has none.
gives_rules() {
  awk '
    /^\tif [A-Za-z_][A-Za-z0-9_]*\.Rules == nil \{[ \t]*$/ { none_block = 1; next }
    /^\t}/ { none_block = 0 }
    (/^\t[A-Za-z_][A-Za-z0-9_]*\.Rules = / || (none_block && /^\t\t[A-Za-z_][A-Za-z0-9_]*\.Rules = /)) && !/= nil[ \t]*$/ { found = 1 }
    END { exit !found }'
}

# uncalled: of the policy builder's code on stdin, the calls of netpol.Egress that no call of isolatedEgress
# at the top level of the same function comes before. A file with no call of netpol.Egress is reported too.
uncalled() {
  awk '
    /^func / { called = 0 }
    /^\t(defer )?isolatedEgress\(/ { called = 1 }
    /netpol\.Egress\(/ { calls++; if (!called) print }
    END { if (!calls) print "there is no call of netpol.Egress" }'
}

# check_egress_function <code of the egress builder>: program-container/open-egress, what its function must do.
check_egress_function() {
  local body
  body="$(function_of isolatedEgress <<<"$1")"
  if [ -z "${body}" ]; then
    arch_fail open-egress "${egress_builder} has no function isolatedEgress, so the server gets no egress policy of its own"
    return
  fi
  grep -qE $'^\t[A-Za-z_][A-Za-z0-9_]*\\.Egress = netpol\\.EgressDeclared[[:space:]]*$' <<<"${body}" ||
    arch_fail open-egress "${egress_builder} does not always set the egress mode to netpol.EgressDeclared"
  gives_rules <<<"${body}" || arch_fail open-egress "${egress_builder} does not always give the workload rules"
  report open-egress "${egress_builder}" "returns early on something other than spec.isolatedExecution being nil" \
    "$(early_returns <<<"${body}")"
}

# check_destinations <code of the egress builder>: program-container/open-egress, what it must not set.
check_destinations() {
  local field='(Defaults|Services|Bus|AllowedServices|AllowedHosts|AllowedCIDRs)'
  local set="\\.${field}(\\[[^]]*\\]|\\.[A-Za-z0-9_]+)*[[:space:]]*([+]?=([^=]|\$))"
  set+="|(^|[{,])[[:space:]]*${field}[[:space:]]*:([^=]|\$)"
  report open-egress "${egress_builder}" "adds a destination of its own" "$(grep -E "${set}" <<<"$1")"
  report open-egress "${egress_builder}" "sets another egress mode" \
    "$(grep -E '\.Egress[[:space:]]*=([^=]|$)' <<<"$1" | grep -vE '=[[:space:]]*netpol\.EgressDeclared[[:space:]]*$')"
}

# runs_here: of the function remoteRunner on stdin, the returns of no client and no error outside the block
# taken when off is true (allowance program-container/declared-off).
runs_here() {
  awk '
    /^\tif off \{[ \t]*$/ { off_block = 1; next }
    /^\t}/ { off_block = 0 }
    !off_block && /(^|[^A-Za-z0-9_])return[ \t]+nil,[ \t]*nil([^A-Za-z0-9_]|$)/'
}

# check_server_start <code of the sandbox server start>: program-container/server-runs-program.
check_server_start() {
  local body
  body="$(function_of remoteRunner <<<"$1")"
  if [ -z "${body}" ]; then
    arch_fail server-runs-program "${server_start} has no function remoteRunner, so nothing shows the server refuses to run programs itself"
    return
  fi
  report server-runs-program "${server_start}" "runs programs in the server without confinement declared off" \
    "$(runs_here <<<"${body}")"
}

# program-container/nothing-read: a builder is missing, and then no other case is judged.
missing=0
for file in "${program_builder}" "${pod_builder}" "${egress_builder}" "${policy_builder}" "${server_start}"; do
  [ -f "${file}" ] || { arch_fail nothing-read "${file} is not in the tree"; missing=1; }
done
[ "${missing}" -eq 0 ] || arch_done

if ! code="$(arch_read_production_code '^')"; then
  arch_fail nothing-read "there is no program source to read the builders from"
  arch_done
fi
program_code="$(code_of "${program_builder}" <<<"${code}")"
pod_code="$(code_of "${pod_builder}" <<<"${code}")"

# program-container/server-volume. The image volumes (imageVolumesOf), mounted read-only, are not among these
# (allowance program-container/image-volumes), and neither are the program container's own scratch volumes.
end='([^A-Za-z0-9_]|$)'
held="(server|Containers\[0\])\.VolumeMounts${end}"
held+="|(buildMCPServerVolumes|secretVolumesOf|emptyDirVolumesOf|emptyDirVolumeMounts|emptyDirVolumeName|buildUserSidecars|appendFreeMounts)${end}"
held+="|Spec\.SecretVolumes${end}|PersistentVolumeClaim|HostPath|(^|[^A-Za-z0-9_])EnvFrom${end}"
# A copy of the whole server container carries its mounts and environment sources.
held+="|=[[:space:]]*(\*server([^A-Za-z0-9_.]|$)|\*?server\.DeepCopy\(|\*?spec\.Containers\[0\]([^A-Za-z0-9_.]|$)|\*?spec\.Containers\[0\]\.DeepCopy\()"
report server-volume "${program_builder}" "gives the program container what the server holds" \
  "$(grep -E "${held}" <<<"${program_code}")"

check_privilege "${program_builder}" "${program_code}"
check_privilege "${pod_builder}" "${pod_code}"

# program-container/open-egress
egress_code="$(code_of "${egress_builder}" <<<"${code}")"
check_egress_function "${egress_code}"
check_destinations "${egress_code}"
report open-egress "${policy_builder}" "does not call isolatedEgress before netpol.Egress" \
  "$(code_of "${policy_builder}" <<<"${code}" | uncalled)"

# program-container/server-runs-program
check_server_start "$(code_of "${server_start}" <<<"${code}")"

arch_done
