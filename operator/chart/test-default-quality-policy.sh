#!/usr/bin/env bash
# Render test for the operator chart's default MCPQualityPolicy: it names no crew and asks none,
# and it keeps allowing the servers it does not block (fallbackAction allow). Needs helm and yq.
# Run from anywhere: operator/chart/test-default-quality-policy.sh
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
chart="$here/kubemoot-operator"
helm dependency build "$chart" >/dev/null

fail() { echo "FAIL: $*" >&2; exit 1; }
out="$(helm template kubemoot-operator "$chart" --namespace kubemoot \
  --set internalAgents.enabled=true --set internalAgents.qualityEvaluator.enabled=true)"
field() { yq -N "select(.kind == \"MCPQualityPolicy\" and .metadata.name == \"default-quality-policy\") | .spec.considering.$1" <<<"$out"; }

[ "$(field enabled)" = "false" ] || fail "the default policy asks a crew: considering.enabled is $(field enabled)"
[ "$(field crewRef)" = "null" ] || fail "the default policy names a crew"
[ "$(field agentRef)" = "null" ] || fail "the default policy names an agent"
[ "$(field fallbackAction)" = "allow" ] || fail "the default policy no longer allows: fallbackAction is $(field fallbackAction)"
echo "PASS: default quality policy render test"
