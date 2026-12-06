#!/usr/bin/env bash
# Rule: dashboards-through-the-map
# ADL: NEVER [dashboards-through-the-map] a Kubemoot UI reaches a dashboard any way but by following the paths of the dashboard map, joined to the base address that UI's own setting names, and draws no time-series chart of its own: the Kubemoot dashboard (the dashboard directory) names no chart library in its dependency files or sources (chart.js, echarts, recharts, d3, uplot, apexcharts, plotly, with their wrappers and script tags), calls no dashboard product's API (/api/dashboards, /api/ds/query), and the chart publishes the map with at least one entry; there is no known exception
# Generated from adl/ by prompts/generate-fitness.md. Regenerate; never hand-edit.
# Engine: grep over the dashboard's dependency files and sources (no dependency-cruiser: the check is a name scan, and one script covers the manifests, the lockfile, the sources and the chart).
set -uo pipefail
# shellcheck source=lib/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/lib.sh"
arch_init dashboards-through-the-map "${1:-}"
q="[\"']"
map=operator/chart/kubemoot-operator/dashboard-map/map.json
# Anchors, checked in the main shell: the dashboard's manifest, and the published map with at least one entry.
[ -f dashboard/package.json ] || arch_fail "dashboard/package.json is missing, so nothing can be checked"
if [ ! -f "${map}" ]; then
  arch_fail "${map} is missing: the dashboards are reached through the map, so the map must be published"
elif ! jq -e '.version == 1 and (.entries | length) > 0' "${map}" >/dev/null 2>&1; then
  arch_fail "${map} is not a version 1 map with at least one entry"
fi
# Chart libraries and their wrappers, as a package name (chart.js, echarts, recharts, d3 and its d3-* modules, uplot, apexcharts, plotly).
# A name counts only whole: the dashboard's own crew-chart.js (a Helm chart helper) is not a library.
names='chart\.js|chartjs-[a-z0-9-]+|svelte-chartjs|react-chartjs-2|echarts|echarts-for-react|svelte-echarts|recharts|d3|d3-[a-z0-9-]+|uplot|uplot-[a-z0-9-]+|apexcharts|svelte-apexcharts|react-apexcharts|plotly|plotly\.js[a-z0-9.-]*|react-plotly\.js'
# A dependency file names one: the manifest and the lockfile (their checksums are blanked by arch_dep_hits).
while IFS= read -r hit; do
  [ -n "${hit}" ] && arch_fail "the dashboard depends on a chart library, and a UI draws no time-series chart of its own: ${hit}"
done < <(arch_dep_hits "[\"/](${names})\"" | grep -E '^\./dashboard/' || true)
# The sources import one: a static or side-effect import, a from line, a require( or a dynamic import(, or a script tag that loads one.
imp="(from|import|require)[[:space:]]*\\(?[[:space:]]*${q}(${names})(${q}|/)"
cdn="<script[^>]*(/|${q})(chart(\\.min)?\\.js|echarts(\\.min)?\\.js|uplot[a-z.]*\\.js|apexcharts(\\.min)?\\.js|plotly[a-z0-9.-]*\\.js|d3(\\.min|\\.v[0-9]+(\\.min)?)?\\.js)"
skip='^\./(\.svelte-kit|build|dist|coverage)/'
uses="$(cd dashboard 2>/dev/null && arch_scan "${imp}|${cdn}" "${skip}" drop '*.ts' '*.js' '*.mjs' '*.svelte' '*.html')"
while IFS= read -r line; do
  [ -n "${line}" ] && arch_fail "the dashboard source loads a chart library, and a UI draws no time-series chart of its own: ${line}"
done <<<"${uses}"
# This script scans dashboard/ only (its sources and its chart under dashboard/charts): a UI follows the map's paths and calls no dashboard product's API.
calls="$(cd dashboard 2>/dev/null && arch_scan '/api/(dashboards|ds/query)' "${skip}" drop '*.ts' '*.js' '*.mjs' '*.svelte' '*.html' '*.yaml' '*.yml' '*.tpl')"
while IFS= read -r line; do
  [ -n "${line}" ] && arch_fail "the dashboard calls a dashboard product's API, and a UI only follows the map's paths: ${line}"
done <<<"${calls}"
arch_done
