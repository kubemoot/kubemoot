# shellcheck shell=bash
# Shared by every fitness function. Hand-written and tested by verify/test-verify.sh; a generator never writes it.
# A function is `bash fitness/<rule-id>.sh [root]`: exit 0 = the rule holds in root (default: the
# repository), exit 1 = a violation, each printed with the rule's ADL line.

ARCH_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
ARCH_REPO="$(cd "${ARCH_DIR}/.." && pwd)"
# shellcheck source=sources.sh
source "${ARCH_DIR}/fitness/lib/sources.sh"

# arch_statements: every ADL statement, one per line (file, line, keyword, ref, text; see adl.awk).
arch_statements() { awk -f "${ARCH_DIR}/fitness/lib/adl.awk" "${ARCH_DIR}"/adl/*.adl; }

# arch_init <rule-id> [root]: enter root and load the rule's headline (ADL_LINE) and its case ids (ARCH_CASES,
# space separated, empty for a rule of one line). ARCH_START_DIR is the directory the function started in.
arch_init() {
  RULE="$1"
  ARCH_START_DIR="$(pwd)"
  ROOT="$(cd "${2:-${ARCH_REPO}}" && pwd)"
  FAILURES=0
  ADL_LINE="$(arch_statements | awk -F'\t' -v r="${RULE}" '$4 == r { print $5; exit }')"
  ARCH_CASES="$(arch_statements | awk -F'\t' -v r="${RULE}/" 'index($4, r) == 1 { printf "%s%s", sep, substr($4, length(r) + 1); sep = " " }')"
  [ -n "${ADL_LINE}" ] || { echo "FAIL [${RULE}] no such rule in architecture/adl" >&2; exit 2; }
  cd "${ROOT}" || exit 2
  # Every arch_fail is also written to a file, so one made in a subshell (a pipeline, a $(...) or a <(...)) still counts.
  # The file is unlinked at once and kept open for writing and for reading, so nothing is left behind however the function exits.
  local log
  log="$(mktemp "${TMPDIR:-/tmp}/arch-fail.XXXXXX")"
  # shellcheck disable=SC2094 # one descriptor writes the file and the other reads it back from the start
  exec {ARCH_FAIL_FD}>"${log}" {ARCH_FAIL_RD}<"${log}"
  rm -f "${log}"
}

# arch_fail [case] <message>: report one violation. When the first word is a case id of the rule, the line names
# the case, FAIL [<rule>/<case>]; otherwise it names the rule, FAIL [<rule>].
arch_fail() {
  local tag="${RULE}"
  if [ "$#" -gt 0 ] && [ -n "$1" ] && [[ " ${ARCH_CASES} " == *" $1 "* ]]; then
    tag="${RULE}/$1"
    shift
  fi
  echo "FAIL [${tag}] $*" >&2
  FAILURES=$((FAILURES + 1))
  if [ -n "${ARCH_FAIL_FD:-}" ]; then echo "${tag}" >&"${ARCH_FAIL_FD}"; fi
}

# arch_done: exit 1 when any violation was reported, in this shell or in a subshell; else print PASS.
arch_done() {
  if [ -n "${ARCH_FAIL_RD:-}" ]; then
    FAILURES=$(($(wc -l <&"${ARCH_FAIL_RD}") + 0))
  fi
  if [ "${FAILURES}" -gt 0 ]; then
    echo "[${RULE}] ${FAILURES} violation(s) of: ${ADL_LINE}" >&2
    exit 1
  fi
  echo "PASS [${RULE}]"
}

# arch_scan <regex> <skip-path-regex> <comments:keep|drop> <include-glob>...
# Prints file:line:text for each production source line matching regex. Tests, test data, the
# architecture directory, node_modules and (with comments=drop) comment lines never count.
arch_scan() {
  local regex="$1" skip="$2" comments="$3"
  shift 3
  local -a include=()
  local g
  for g in "$@"; do include+=("--include=${g}"); done
  local hits
  hits="$(grep -rInE "${include[@]}" --exclude-dir=node_modules --exclude-dir=.git \
    --exclude-dir=testdata -e "${regex}" . 2>/dev/null || true)"
  # Only the path (before the first colon) decides whether a hit is a test or the architecture directory.
  hits="$(awk -F: '$1 !~ /(_test\.go|\.test\.ts|\.spec\.ts|Test\.java|IT\.java|\/src\/test\/|\/tests?\/)$|\/src\/test\/|\/tests?\/|^\.\/architecture\//' <<<"${hits}")"
  if [ -n "${skip}" ]; then hits="$(grep -vE "${skip}" <<<"${hits}" || true)"; fi
  if [ "${comments}" = drop ]; then
    hits="$(grep -vE '^[^:]+:[0-9]+:[[:space:]]*(//|#|\*|/\*)' <<<"${hits}" || true)"
  fi
  [ -z "${hits}" ] || printf '%s\n' "${hits}"
  return 0
}

# arch_commit_messages <base>: every commit message from base to HEAD.
arch_commit_messages() { git log --format='%B' "$1..HEAD"; }

# arch_has_marker <base>: a commit since base says feat!, BREAKING CHANGE or Removes (a recorded decision).
arch_has_marker() {
  arch_commit_messages "$1" | grep -qE '^[a-z]+(\([^)]*\))?!:|^BREAKING CHANGE|^Removes:' ||
    git log --format='%s' "$1..HEAD" | grep -qE '^[a-z]+(\([^)]*\))?!:'
}

# arch_dep_hits <extended-regex> [exception-regex]: prints file:line:text for each dependency-file line (comment lines dropped)
# that matches the regex and not the exception (arch_read_dependency_files, so a checksum or an integrity hash never matches).
# Fails the rule when the tree has no dependency file, so a rule never passes vacuously; the failure counts even when this
# runs in a subshell.
arch_dep_hits() {
  local regex="$1" except="${2:-}" hits
  if ! hits="$(arch_read_dependency_files "${regex}")"; then
    arch_fail "no dependency file (go.mod, Gradle, Maven, Python or Node) found, so nothing can be checked"
    return 0
  fi
  if [ -n "${except}" ]; then hits="$(grep -vE "${except}" <<<"${hits}" || true)"; fi
  [ -z "${hits}" ] || printf '%s\n' "${hits}"
  return 0
}
