#!/usr/bin/env bash
# Rule: dashboards-through-the-map
# ADL: NEVER [dashboards-through-the-map] a Kubemoot UI reaches a dashboard any way but by following the paths of the dashboard map, joined to the base address that UI's own setting names, and draws no time-series chart of its own
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: arch_read_dependency_files, arch_read_production_code, arch_read_shell_scripts and arch_read_chart_files restricted to the dashboard directory, find and awk over its html pages, and jq over the dashboard map, judged by bash extended regular expressions.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init dashboards-through-the-map "${1:-}"

map=operator/chart/kubemoot-operator/dashboard-map/map.json
in_dashboard='^\./dashboard/'
# Allowances: topology-graph (cytoscape and its extensions are not in the list), own-chart-helper (a name that only begins with chart, such as crew-chart.js, does not match).
# A chart library by name, whole: a wrapper may begin with svelte-, react- or vue-; chartjs- and d3- are modules; chart.js may carry a version or a suffix.
# The dashboard's own crew-chart.js and cytoscape do not begin with a library name, so they are not matched.
lib_re='^((svelte|react|vue)-)?((chartjs|echarts|recharts|d3|uplot|apexcharts|plotly)([-.].*)?|chart(\.[a-z0-9]+)*\.js(-.*)?)$'

# is_lib <name>: true when the name, without its scope and its version, is a chart library.
is_lib() {
  local n="${1,,}"
  n="${n#@*/}"
  n="${n%%@*}"
  [[ ${n} =~ ${lib_re} ]]
}

# is_lib_path <url or path>: true when any segment of it, without a query, is a chart library.
is_lib_path() {
  local seg
  local -a segs
  IFS=/ read -r -a segs <<<"${1%%\?*}"
  for seg in "${segs[@]}"; do
    if [ -n "${seg}" ] && is_lib "${seg}"; then return 0; fi
  done
  return 1
}

# in_dir <evidence>: the lines of the dashboard directory only (outside-dashboard: a library named elsewhere is not this rule's concern).
in_dir() { grep -E "${in_dashboard}" <<<"$1" || true; }

# quoted <regex> <text>: the quoted strings that the regex finds in the text, without their quotes.
quoted() {
  { grep -oiE -- "$1" <<<"$2" || true; } | sed -E "s/^[^'\"]*['\"]//; s/['\"]\$//"
}

# each_line <evidence> <function> <case>: calls the function with the case, the path and the text of every evidence line.
each_line() {
  local line path text
  while IFS= read -r line; do
    [ -n "${line}" ] || continue
    path="${line%%:*}"
    text="${line#*:}"
    text="${text#*:}"
    "$2" "$3" "${path}" "${text}"
  done <<<"$1"
}

# check_dependency: a quoted package name of a dependency line, without a node_modules path before it.
check_dependency() {
  local item name
  while IFS= read -r item; do
    [ -n "${item}" ] || continue
    name="${item##*node_modules/}"
    if is_lib "${name}"; then arch_fail "$1" "$2 names the chart library ${name}: ${3#"${3%%[![:space:]]*}"}"; fi
  done < <(quoted '"[^"]+"' "$3" | sed -E "s/^\"//; s/\"\$//")
}

# check_import: a module that an import, from, require or dynamic import names.
check_import() {
  local spec name
  while IFS= read -r spec; do
    [ -n "${spec}" ] || continue
    case "${spec}" in
      ./* | ../* | /* | \$* | \~*) continue ;;
      *://*) is_lib_path "${spec}" || continue ;;
      @*/*) name="$(cut -d/ -f2 <<<"${spec}")"; is_lib "${name}" || continue ;;
      *) name="${spec%%/*}"; is_lib "${name}" || continue ;;
    esac
    arch_fail "$1" "$2 imports the chart library ${spec}"
  done < <(quoted "(^|[^A-Za-z0-9_])(from|import|require)[[:space:]]*\(?[[:space:]]*['\"][^'\"]+['\"]" "$3")
}

# check_script_tag: a script tag whose src is a chart library.
check_script_tag() {
  local src
  while IFS= read -r src; do
    [ -n "${src}" ] || continue
    if is_lib_path "${src}"; then arch_fail "$1" "$2 loads the chart library script ${src}"; fi
  done < <(quoted "<script[^>]*[[:space:]]src[[:space:]]*=[[:space:]]*['\"][^'\"]+['\"]" "$3" | sed -E "s/.*[[:space:]]src[[:space:]]*=[[:space:]]*['\"]//")
}

# check_api: a dashboard product's API path.
check_api() {
  arch_fail "$1" "$2 calls a dashboard product's API: $3"
}

# Comment lines are never read (comments-not-read); the readers drop them, and pages drops them itself.
# pages: the html pages of the dashboard directory (build output and tests never count), their comments removed, as ./path:line:text.
pages() {
  local f
  find ./dashboard \( -name node_modules -o -name .git -o -name .svelte-kit -o -name build -o -name dist -o -name target -o -name .gradle -o -name vendor \
    -o -name test -o -name tests -o -name testdata -o -name __tests__ \) -prune -o -type f -name '*.html' -print | LC_ALL=C sort |
    while IFS= read -r f; do
      awk -v p="${f}" '{ line = $0
        while (c && (i = index(line, "-->")) > 0) { line = substr(line, i + 3); c = 0 }
        if (c) next
        while ((i = index(line, "<!--")) > 0) { rest = substr(line, i + 4); if ((j = index(rest, "-->")) > 0) line = substr(line, 1, i - 1) substr(rest, j + 3); else { line = substr(line, 1, i - 1); c = 1 } }
        if (line ~ /^[[:space:]]*(\/\/|\*|\/\*)/) next
        print p ":" NR ":" line }' "${f}"
    done
}

# nothing-read: the dashboard holds no package.json, so nothing was checked and no other case is judged.
if [ ! -f dashboard/package.json ]; then
  arch_fail nothing-read "dashboard/package.json is missing, so nothing was checked"
  arch_done
fi

# chart-dependency: a dependency file of the dashboard names a chart library.
dep_hits="$(arch_read_dependency_files '"')" || dep_hits=""
each_line "$(in_dir "${dep_hits}")" check_dependency chart-dependency

# chart-import: a source of the dashboard imports a chart library.
src_hits="$(arch_read_production_code 'import|from|require')" || src_hits=""
each_line "$(in_dir "${src_hits}")" check_import chart-import

# chart-script-tag: a source or an html page of the dashboard loads a chart library with a script tag.
src_tags="$(arch_read_production_code '<script')" || src_tags=""
each_line "$(in_dir "${src_tags}")" check_script_tag chart-script-tag
each_line "$(pages | grep -iF '<script' || true)" check_script_tag chart-script-tag

# dashboard-api-call: a source, script or chart template of the dashboard calls /api/dashboards or /api/ds/query.
api='/api/(dashboards|ds/query)'
for reader in arch_read_production_code arch_read_shell_scripts arch_read_chart_files; do
  api_hits="$("${reader}" "${api}")" || api_hits=""
  each_line "$(in_dir "${api_hits}")" check_api dashboard-api-call
done

# dashboard-api-call-in-page: an html page of the dashboard names /api/dashboards or /api/ds/query.
each_line "$(pages | grep -iE "${api}" || true)" check_api dashboard-api-call-in-page

# map-missing and map-empty: the operator chart publishes the dashboard map, version 1, with at least one entry.
if [ ! -f "${map}" ]; then
  arch_fail map-missing "${map} is not published"
elif ! jq -e '.version == 1 and (.entries | type == "array" and length > 0)' "${map}" >/dev/null 2>&1; then
  arch_fail map-empty "${map} is not version 1 or holds no entry"
fi
arch_done
