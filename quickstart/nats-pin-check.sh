#!/usr/bin/env bash
# Fails when the NATS chart the installer pins (quickstart/nats-chart/Chart.yaml) and the nats-server
# the Go modules embed (every go.mod's github.com/nats-io/nats-server/v2) are not on one minor, or when
# the pin is missing or not an exact X.Y.Z. The nats chart's version is its server's version from
# 2.12 on, so the chart's server minor is read from the pin.
# Usage: nats-pin-check.sh [REPO_ROOT]   (default: the repository this file is in; exit 0 = in step)
set -euo pipefail

root="${1:-$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)}"
pin="${root}/quickstart/nats-chart/Chart.yaml"
semver='^[0-9]+\.[0-9]+\.[0-9]+$'

[ -f "$pin" ] || { echo "nats-pin: ${pin} is missing; the installer files must pin the NATS chart" >&2; exit 1; }
chart="$(yq '.dependencies[] | select(.name == "nats") | .version' "$pin")"
if ! [[ "$chart" =~ $semver ]]; then
  echo "nats-pin: the nats dependency in ${pin} is [${chart}], not an exact X.Y.Z" >&2
  exit 1
fi
chart_minor="${chart%.*}"
if [ "${chart_minor%%.*}" -lt 2 ] || { [ "${chart_minor%%.*}" -eq 2 ] && [ "${chart_minor#*.}" -lt 12 ]; }; then
  echo "nats-pin: chart ${chart} predates 2.12, whose version does not name its server; this check cannot read the server minor" >&2
  exit 1
fi

# Fixture and testdata trees hold go.mod files that break rules on purpose or pin old copies; they are
# not modules the product builds, so they do not count.
mapfile -t mods < <(find "$root" -name go.mod -not -path '*/node_modules/*' -not -path '*/architecture/fixtures/*' \
  -not -path '*/architecture/healthy/*' -not -path '*/testdata/*' | sort)
seen=0 bad=0
for mod in "${mods[@]}"; do
  ver="$(sed -nE 's#^[[:space:]]*(require[[:space:]]+)?github.com/nats-io/nats-server/v2[[:space:]]+v([0-9]+\.[0-9]+)\.[0-9]+.*#\2#p' "$mod" | head -n 1)"
  [ -n "$ver" ] || continue
  seen=$((seen + 1))
  if [ "$ver" != "$chart_minor" ]; then
    echo "nats-pin: ${mod#"${root}"/} embeds nats-server ${ver}.x, the pinned chart ${chart} serves ${chart_minor}.x" >&2
    bad=$((bad + 1))
  fi
done
if [ "$seen" -eq 0 ]; then echo "nats-pin: no go.mod under ${root} names nats-server/v2" >&2; exit 1; fi
[ "$bad" -eq 0 ] || exit 1
echo "nats-pin: chart ${chart} and ${seen} go.mod file(s) are on nats-server ${chart_minor}.x"
