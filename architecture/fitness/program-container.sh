#!/usr/bin/env bash
# Rule: program-container
# ADL: NEVER [program-container] the container that runs agent-written programs reaches what the server holds, or a container of its pod asks for more privilege
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: the production-code reader, judged by awk and grep over the two builders
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init program-container "${1:-}"

program_builder=operator/internal/controller/mcpserver_isolated_execution.go
pod_builder=operator/internal/controller/mcpserver_controller.go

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

# program-container/nothing-read: a builder is missing, and then no other case is judged.
missing=0
for file in "${program_builder}" "${pod_builder}"; do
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

arch_done
