#!/usr/bin/env bash
# Render test for the dashboard map: the ConfigMap kubemoot-dashboard-map, in the operator's
# namespace, labelled kubemoot.ai/dashboard-map, holding map.json byte for byte as the chart
# ships it, and absent when the dashboards are off. The map's schema and its dashboard and panel
# references are checked by the Go test in operator/pkg/dashboardmap. Needs helm, yq and jq.
# Run from anywhere: operator/chart/test-dashboard-map.sh
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
chart="$here/kubemoot-operator"
helm dependency build "$chart" >/dev/null
fail() { echo "FAIL: $*" >&2; exit 1; }
render() { helm template t "$chart" -n operators "$@"; }
cm='select(.kind == "ConfigMap" and .metadata.name == "kubemoot-dashboard-map")'

out="$(render)"
[ "$(yq -N "$cm | .metadata.namespace" <<<"$out")" = "operators" ] || fail "the map is not in the operator's namespace"
[ "$(yq -N "$cm | .metadata.labels.\"kubemoot.ai/dashboard-map\"" <<<"$out")" = "true" ] || fail "the map has no kubemoot.ai/dashboard-map label"
rendered="$(yq -N "$cm | .data.\"map.json\"" <<<"$out")"
[ "$(jq -S . <<<"$rendered")" = "$(jq -S . "$chart/dashboard-map/map.json")" ] || fail "the rendered map differs from dashboard-map/map.json"
[ "$(jq -r '.version, .adapter' <<<"$rendered" | tr '\n' ' ')" = "1 grafana " ] || fail "the map has the wrong version or adapter"
# Paths only: no entry holds a scheme or a host.
[ "$(jq '[.entries[].path | select(test("^/") | not)] | length' <<<"$rendered")" = 0 ] || fail "a path is not a bare path"
# The map follows the dashboards: off with them.
[ -z "$(render --set grafana.dashboards.enabled=false | yq -N "$cm")" ] || fail "the map renders with the dashboards off"
echo "PASS: dashboard map"
