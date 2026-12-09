#!/usr/bin/env bash
# Rule: dashboards-through-the-map
# ADL: NEVER [dashboards-through-the-map] a Kubemoot UI reaches a dashboard any way but by following the paths of the dashboard map, joined to the base address that UI's own setting names, and draws no time-series chart of its own
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: arch_read_dependency_files, arch_read_production_code, arch_read_shell_scripts and arch_read_chart_files (their lines, restricted to the dashboard directory), judged with grep; the dashboard map is read with jq.
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init dashboards-through-the-map "${1:-}"

dashboard=dashboard
map=operator/chart/kubemoot-operator/dashboard-map/map.json
# A chart library is met by its whole name: chart.js and chartjs-, echarts, recharts, d3 and d3-, uplot, apexcharts and plotly, and their
# react-, svelte- and vue- wrappers. A name that only begins with chart (crew-chart.js) is not one (dashboards-through-the-map/own-chart-helper),
# and neither is cytoscape or an extension of it (dashboards-through-the-map/topology-graph).
lib='(^|[^a-z0-9_.@-])(chart\.js|chartjs[-a-z0-9.]*|echarts[-a-z0-9]*|recharts|d3|d3-[a-z0-9-]+|uplot|apexcharts|plotly[-.a-z0-9]*|(react|svelte|vue)-(chartjs|chart\.js|echarts|apexcharts|plotly|uplot|d3|recharts)[-a-z0-9.]*)([^a-z0-9-]|$)'
importing='(^|[^a-z0-9_])(import|from|require)([^a-z0-9_]|$)'
in_dashboard="^\./${dashboard}/"

report() { # <case> <hits>: one finding per line
  local c="$1" line
  while IFS= read -r line; do
    [ -n "${line}" ] && arch_fail "${c}" "${line}"
  done <<<"$2"
}

# dashboard_lines <reader> <pattern>: the lines of a reader that sit in the dashboard directory. A reader that had nothing to read adds nothing.
dashboard_lines() { "$1" "$2" | grep -E "${in_dashboard}" || true; }

# dashboards-through-the-map/nothing-read: the dashboard holds no package.json, so nothing else is judged.
if [ ! -f "${dashboard}/package.json" ]; then
  arch_fail nothing-read "${dashboard}/package.json is missing, so nothing was checked"
  arch_done
fi

# dashboards-through-the-map/chart-dependency: the manifest and the lockfile. A chart library outside the dashboard
# (dashboards-through-the-map/outside-dashboard) and a comment line (dashboards-through-the-map/comments-not-read) are not read.
report chart-dependency "$(dashboard_lines arch_read_dependency_files "${lib}")"

# dashboards-through-the-map/chart-import
code="$(dashboard_lines arch_read_production_code "${lib}")"
report chart-import "$(grep -E "${importing}" <<<"${code}" | grep -vE '<script[^>]*src=' || true)"

# dashboards-through-the-map/chart-script-tag: in the code, and in the HTML pages of the dashboard, which no library reader lists.
pages="$(_arch_find -name '*.html' | _arch_without_tests | _arch_grep "${lib}" | grep -E "${in_dashboard}" || true)"
report chart-script-tag "$(grep -E '<script[^>]*src=' <<<"${code}${code:+$'\n'}${pages}" || true)"

# dashboards-through-the-map/dashboard-api-call: a source, a script or a chart template of the dashboard.
api='/api/dashboards|/api/ds/query'
report dashboard-api-call "$({
  dashboard_lines arch_read_production_code "${api}"
  dashboard_lines arch_read_shell_scripts "${api}"
  dashboard_lines arch_read_chart_files "${api}"
} | sort -u)"

# dashboards-through-the-map/map-missing and dashboards-through-the-map/map-empty
if [ ! -f "${map}" ]; then
  arch_fail map-missing "${map} is not published"
elif ! jq -e '.version == 1 and ((.entries // []) | length) > 0' "${map}" >/dev/null 2>&1; then
  arch_fail map-empty "${map} is not version 1, or holds no entry"
fi
arch_done
