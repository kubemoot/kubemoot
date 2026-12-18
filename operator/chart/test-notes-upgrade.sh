#!/usr/bin/env bash
# The chart's NOTES tell an upgrade to apply the chart's CRDs first (Helm never upgrades the crds/
# directory of a chart), and an install does not get that note.
# Needs helm (a client-side dry run; no cluster). Run from anywhere: operator/chart/test-notes-upgrade.sh
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
chart="$here/kubemoot-operator"
helm dependency build "$chart" >/dev/null

fail() { echo "FAIL: $*" >&2; exit 1; }
notes() { helm "$@" kubemoot-operator "$chart" --namespace kubemoot --dry-run=client; }

up="$(notes upgrade --install 2>&1)"
grep -q "apply the chart's CRDs first" <<<"$up" || fail "an upgrade's notes do not tell it to apply the CRDs first"
grep -q "helm show crds" <<<"$up" || fail "an upgrade's notes do not give the command"
grep -q "Kubemoot operator installed" <<<"$up" || fail "an upgrade's notes lost the first line"
inst="$(notes install 2>&1)"
grep -q "Kubemoot operator installed" <<<"$inst" || fail "an install's notes lost the first line"
if grep -q "apply the chart's CRDs first" <<<"$inst"; then fail "an install's notes carry the upgrade note"; fi
echo "ok   the CRDs-first note is on an upgrade and not on an install"
