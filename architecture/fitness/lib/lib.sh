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

# arch_dep_files: every dependency file of every component (Go, Gradle, Maven, Python, Node), sorted: the manifests, the Gradle
# version catalog and settings, the Python setup files, and the lockfiles that carry transitive dependencies (go.sum and
# package-lock.json). node_modules, .git and the architecture directory (its fixtures) never count.
arch_dep_files() {
  find . \( -name node_modules -o -name .git -o -path ./architecture \) -prune -o -type f \
    \( -name go.mod -o -name go.sum -o -name 'build.gradle*' -o -name 'settings.gradle*' -o -name libs.versions.toml \
       -o -name 'requirements*.txt' -o -name 'requirements*.in' -o -name Pipfile -o -name setup.py -o -name pyproject.toml \
       -o -name package.json -o -name package-lock.json -o -name pom.xml \) -print | sort
}

# arch_dep_hits <extended-regex> [exception-regex]: prints file:line:text for each dependency-file line (comment lines dropped)
# that matches the regex and not the exception. A checksum or an integrity hash is blanked before the match, so a lockfile line
# matches on its module name only. Fails the rule when the tree has no dependency file, so a rule never passes vacuously.
arch_dep_hits() {
  local regex="$1" except="${2:-}" files f
  files="$(arch_dep_files)"
  if [ -z "${files}" ]; then
    arch_fail "no dependency file (go.mod, Gradle, Maven, Python or Node) found, so nothing can be checked"
    return 0
  fi
  while IFS= read -r f; do
    sed -E 's# h1:[A-Za-z0-9+/=]+##; s#"integrity": "[^"]*"##' "${f}" | grep -nE -i "${regex}" | sed "s#^#${f}:#" |
      grep -vE '^[^:]+:[0-9]+:[[:space:]]*(//|#|\*|/\*)' |
      { if [ -n "${except}" ]; then grep -vE "${except}"; else cat; fi; } || true
  done <<<"${files}"
}
