#!/usr/bin/env bash
# The chart's NOTES tell a person who upgrades to apply the chart's CRDs first (Helm never upgrades
# the crds/ directory of a chart). Needs helm only: a client-side dry run of an install, no cluster.
# Run from anywhere: operator/chart/test-notes-upgrade.sh
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
chart="$here/kubemoot-operator"
helm dependency build "$chart" >/dev/null

fail() { echo "FAIL: $*" >&2; exit 1; }
if ! out="$(helm install kubemoot-operator "$chart" --namespace kubemoot --dry-run=client 2>&1)"; then
  echo "$out" >&2
  fail "helm could not render the chart's notes"
fi
grep -q "Kubemoot operator installed" <<<"$out" || fail "the notes lost their first line"
grep -q "To upgrade, apply the chart's CRDs first" <<<"$out" || fail "the notes do not tell an upgrade to apply the CRDs first"
grep -q "helm show crds" <<<"$out" || fail "the notes do not give the command"
echo "ok   the notes tell an upgrade to apply the CRDs first"
