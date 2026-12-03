# shellcheck shell=bash
# Shared by every fitness function. Generated from adl/ by prompts/generate-fitness.md.
# A function is `bash fitness/<rule-id>.sh [root]`: exit 0 = the rule holds in root (default: the
# repository), exit 1 = a violation, each printed with the rule's ADL line.

ARCH_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
ARCH_REPO="$(cd "${ARCH_DIR}/.." && pwd)"

# arch_init <rule-id> [root]: enter root and load the rule's ADL line.
arch_init() {
  RULE="$1"
  ROOT="$(cd "${2:-${ARCH_REPO}}" && pwd)"
  FAILURES=0
  ADL_LINE="$(grep -h "\[${RULE}\]" "${ARCH_DIR}"/adl/*.adl | head -n 1)"
  [ -n "${ADL_LINE}" ] || { echo "FAIL [${RULE}] no such rule in architecture/adl" >&2; exit 2; }
  cd "${ROOT}" || exit 2
}

arch_fail() {
  echo "FAIL [${RULE}] $*" >&2
  FAILURES=$((FAILURES + 1))
}

arch_done() {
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
