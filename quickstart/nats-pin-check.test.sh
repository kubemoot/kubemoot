#!/usr/bin/env bash
# Tests nats-pin-check.sh against fixture trees. Usage: bash quickstart/nats-pin-check.test.sh
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
check="${here}/nats-pin-check.sh"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
failures=0
module=github.com/nats-io/nats-server/v2

# tree NAME CHART_VERSION SERVER_VERSION...: a fixture repository with one go.mod per server version.
tree() {
  local name="$1" chart="$2" n=0 v
  shift 2
  mkdir -p "${work}/${name}/quickstart/nats-chart"
  if [ -n "$chart" ]; then
    printf 'apiVersion: v2\nname: pin\nversion: 0.0.0\ndependencies:\n  - name: nats\n    version: %s\n    repository: https://example.test/\n' "$chart" \
      > "${work}/${name}/quickstart/nats-chart/Chart.yaml"
  fi
  for v in "$@"; do
    n=$((n + 1))
    mkdir -p "${work}/${name}/m${n}"
    printf 'module m%s\n\nrequire (\n\t%s v%s\n)\n' "$n" "$module" "$v" > "${work}/${name}/m${n}/go.mod"
  done
}
expect() { # NAME WANT_STATUS ROOT [OUTPUT_PATTERN]
  local got=0 out
  out="$(bash "$check" "$3" 2>&1)" || got=$?
  [ "$got" -ne 0 ] && got=1
  if [ "$got" = "$2" ] && { [ -z "${4:-}" ] || grep -q -- "$4" <<<"$out"; }; then echo "ok   $1"
  else echo "FAIL $1 (status ${got}): ${out}"; failures=$((failures + 1)); fi
}

tree same 2.15.3 2.15.3 2.15.0
expect "same minor passes, whatever the patch" 0 "${work}/same" "on nats-server 2.15.x"
tree newer-server 2.15.3 2.16.0
expect "a go.mod one minor ahead fails" 1 "${work}/newer-server" "embeds nats-server 2.16.x"
tree newer-chart 2.16.1 2.15.3
expect "a chart one minor ahead fails" 1 "${work}/newer-chart" "serves 2.16.x"
tree one-odd 2.15.3 2.15.3 2.14.9
expect "one module on another minor fails" 1 "${work}/one-odd" "m2/go.mod"
tree no-pin ""
expect "a missing pin fails and says so" 1 "${work}/no-pin" "is missing"
tree range 2.15.x 2.15.3
expect "a pin that is not exact fails" 1 "${work}/range" "not an exact"
tree old-chart 1.3.16 2.11.10
expect "an old chart numbering fails" 1 "${work}/old-chart" "predates 2.12"
tree no-server 2.15.3
expect "no go.mod naming the server fails" 1 "${work}/no-server" "names nats-server"
tree fixtures 2.15.3 2.15.3
mkdir -p "${work}/fixtures/architecture/fixtures/r/c" "${work}/fixtures/architecture/healthy/r/b" "${work}/fixtures/x/testdata/y"
for d in architecture/fixtures/r/c architecture/healthy/r/b x/testdata/y; do printf 'module m\n\nrequire %s v2.1.0\n' "$module" > "${work}/fixtures/${d}/go.mod"; done
expect "fixture and testdata go.mod files are not counted" 0 "${work}/fixtures" "on nats-server 2.15.x"
expect "the repository's own pin and modules agree" 0 "$(cd "${here}/.." && pwd)" "on nats-server"

[ "$failures" -eq 0 ] || { echo "${failures} failed"; exit 1; }
echo "all passed"
