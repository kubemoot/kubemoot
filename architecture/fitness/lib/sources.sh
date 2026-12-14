# shellcheck shell=bash
# The evidence readers: one per DEFINE SOURCE of adl/sources.adl, named arch_read_<source> with its hyphens as
# underscores. Sourced by lib.sh. Hand-written and tested by verify/test-verify.sh; a generator never writes them.
#
# A reader returns evidence and never a verdict. It prints lines, each ./path:line:text, or a JSON object, and
# never calls arch_fail. It exits 0 when the source held something to read, even when no line matched, and 1
# when it held nothing (no such file, no chart, a recording missing or not JSON). The function decides what that
# means. A pattern argument is an extended regular expression, matched without regard to letter case against the
# text of a line, never its path; with no pattern every line is printed.
#
# Never read: node_modules, .git, the architecture directory at the root, and build output. Build output is any
# directory named .svelte-kit, build, dist, target, .gradle or vendor, at any depth, so a source package given one of
# those names would not be read; no component has one.

# _arch_find <find name tests>: every file below . that the tests select, as ./path, sorted.
_arch_find() {
  find . \( -name node_modules -o -name .git -o -path ./architecture -o -name .svelte-kit -o -name build \
    -o -name dist -o -name target -o -name .gradle -o -name vendor \) -prune -o -type f \( "$@" \) -print | LC_ALL=C sort
}

# _arch_without_tests: drops test paths from a list on stdin (test files, test directories, test data).
_arch_without_tests() {
  grep -vE '/(test|tests|testdata|__tests__)/|(_test\.(go|py)|\.(test|spec)\.[a-z]+|Tests?\.(java|kt)|[a-z0-9]IT\.(java|kt))$|/test_[^/]*\.py$' || true
}

# _arch_grep [pattern]: the matching lines of the files listed on stdin, as ./path:line:text, comment lines dropped. An
# unreadable file is skipped quietly; a pattern grep cannot read is reported on stderr, never taken for "no match".
_arch_grep() {
  tr '\n' '\0' | xargs -0 -r grep -snHIiE -e "${1:-.}" -- |
    grep -vE '^[^:]+:[0-9]+:[[:space:]]*(//|#|\*|/\*|<!--)' || true
}

# arch_dep_files: every dependency file of every component (Go, Gradle, Maven, Python, Node), sorted: the manifests, the
# Gradle version catalog and settings, the Python setup files, and the lockfiles that carry transitive dependencies (go.sum
# and package-lock.json).
arch_dep_files() {
  _arch_find -name go.mod -o -name go.sum -o -name 'build.gradle*' -o -name 'settings.gradle*' -o -name libs.versions.toml \
    -o -name 'requirements*.txt' -o -name 'requirements*.in' -o -name Pipfile -o -name setup.py -o -name pyproject.toml \
    -o -name package.json -o -name package-lock.json -o -name pom.xml
}

# arch_read_dependency_files [pattern]: the lines of every dependency file (arch_dep_files). A checksum (go.sum h1:) or an
# integrity hash (package-lock.json) is blanked before the match, so a lockfile line matches on its module name only.
# Exit 1: the tree holds no dependency file.
arch_read_dependency_files() {
  local files f
  files="$(arch_dep_files)"
  [ -n "${files}" ] || return 1
  while IFS= read -r f; do
    sed -E 's# h1:[A-Za-z0-9+/=]+##; s#"integrity": "[^"]*"##' "${f}" | grep -nIiE -e "${1:-.}" | awk -v p="${f}" '{ print p ":" $0 }'
  done <<<"${files}" | grep -vE '^[^:]+:[0-9]+:[[:space:]]*(//|#|\*|/\*)' || true
  return 0
}

# arch_read_production_code [pattern]: the lines of every program source (Go, Java, Kotlin, Python, TypeScript, JavaScript,
# Svelte) that is not a test. Exit 1: the tree holds no such file.
arch_read_production_code() {
  local files
  files="$(_arch_find -name '*.go' -o -name '*.java' -o -name '*.kt' -o -name '*.py' -o -name '*.ts' -o -name '*.js' \
    -o -name '*.mjs' -o -name '*.cjs' -o -name '*.svelte' | _arch_without_tests)"
  [ -n "${files}" ] || return 1
  _arch_grep "${1:-}" <<<"${files}"
  return 0
}

# arch_read_production_config [pattern]: the lines of every configuration file (properties and YAML) that is not a test.
# Exit 1: the tree holds no such file.
arch_read_production_config() {
  local files
  files="$(_arch_find -name '*.properties' -o -name '*.yaml' -o -name '*.yml' | _arch_without_tests)"
  [ -n "${files}" ] || return 1
  _arch_grep "${1:-}" <<<"${files}"
  return 0
}

# arch_read_shell_scripts [pattern]: the lines of every shell script (.sh and .bash) that is not a test, the
# repository's own scripts under .github included. Exit 1: the tree holds no shell script.
arch_read_shell_scripts() {
  local files
  files="$(_arch_find -name '*.sh' -o -name '*.bash' | _arch_without_tests)"
  [ -n "${files}" ] || return 1
  _arch_grep "${1:-}" <<<"${files}"
  return 0
}

# arch_read_chart_files [pattern]: the lines of every YAML and template file of every Helm chart (a directory holding
# Chart.yaml, its templates, values and subcharts). Exit 1: the tree holds no chart.
arch_read_chart_files() {
  local charts files c
  charts="$(_arch_find -name Chart.yaml)"
  [ -n "${charts}" ] || return 1
  files="$(while IFS= read -r c; do
    find "$(dirname "${c}")" -type f \( -name '*.yaml' -o -name '*.yml' -o -name '*.tpl' \)
  done <<<"${charts}" | LC_ALL=C sort -u)"
  _arch_grep "${1:-}" <<<"${files}"
  return 0
}

# arch_read_rendered_chart <chart-dir> [helm template flags...]: the chart rendered by helm template, or the recorded render
# rendered.yaml at the root when there is one, which is how a fixture runs offline. The chart is rendered from a copy in a
# temporary directory, its dependencies built there, so the tree being checked is only read, never written.
# Exit 1: no render and no chart, or helm could not render it.
arch_read_rendered_chart() {
  local chart="$1" tmp rc
  shift
  if [ -s rendered.yaml ]; then
    cat rendered.yaml
    return 0
  fi
  [ -f "${chart}/Chart.yaml" ] || return 1
  tmp="$(mktemp -d)"
  _arch_render_copy "${chart}" "${tmp}" "$@"
  rc=$?
  rm -rf "${tmp}"
  return "${rc}"
}

# _arch_render_copy <chart-dir> <tmp-dir> [helm template flags...]: renders a copy of the chart made in tmp-dir. A file://
# dependency is relative to the chart, so the copy names it by the absolute path of the original. A Chart.lock left in the
# original by an earlier helm dependency build names the relative path, so the copy drops it and builds its own.
_arch_render_copy() {
  local src out
  src="$(cd "$1" && pwd)"
  cp -R "${src}" "$2/chart"
  rm -f "$2/chart/Chart.lock"
  sed -i -E "s#(repository:[[:space:]]*[\"']?file://)([^/\"'][^\"']*)#\\1${src}/\\2#" "$2/chart/Chart.yaml"
  helm dependency build "$2/chart" >/dev/null 2>&1 || return 1
  out="$(helm template check "$2/chart" "${@:3}")" || return 1
  printf '%s\n' "${out}"
}

# arch_read_cluster <recording-dir|""> <name> [kubectl get arguments...]: the recording loader. With a directory (relative
# to where the function started, ARCH_START_DIR), the JSON of <dir>/<name>.json; with "", the JSON of kubectl get <arguments>
# -o json on the current context. Exit 1: the recording is missing or empty, kubectl failed, or the result is not a JSON object.
arch_read_cluster() {
  local dir="$1" name="$2" json
  shift 2
  if [ -n "${dir}" ]; then
    case "${dir}" in /*) ;; *) dir="${ARCH_START_DIR:-.}/${dir}" ;; esac
    [ -s "${dir}/${name}.json" ] || return 1
    json="$(cat "${dir}/${name}.json")"
  else
    json="$(kubectl get "$@" -o json)" || return 1
  fi
  jq -e 'type == "object"' >/dev/null 2>&1 <<<"${json}" || return 1
  printf '%s\n' "${json}"
}
