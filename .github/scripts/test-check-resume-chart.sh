#!/usr/bin/env bash
# Tests of check-resume-chart.sh: it passes the repository, and fails a tree where a workflow the chart
# listens to does not resume it, resumes it after a failure, or the chart's group could cancel itself.
set -uo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
repo="$(cd "${here}/../.." && pwd)"
check="${here}/check-resume-chart.sh"
fails=0 n=0
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

expect() { # name want(0|1) root
  n=$((n + 1))
  bash "$check" "$3" >"${work}/out" 2>&1
  got=$?
  if [ "$got" -eq "$2" ]; then echo "ok   $1"; else echo "FAIL $1: want exit $2, got $got"; sed 's/^/       /' "${work}/out"; fails=$((fails + 1)); fi
}
copy() { rm -rf "${work}/t"; mkdir -p "${work}/t/.github"; cp -r "${repo}/.github/workflows" "${work}/t/.github/"; cp -r "${repo}/.github/scripts" "${work}/t/.github/"; }

expect "the repository's workflows resume the chart" 0 "$repo"

copy; sed -i '/^  resume-chart:/,$d' "${work}/t/.github/workflows/release-indexer.yaml"
expect "a workflow with no resume job is caught" 1 "${work}/t"

copy; sed -i "s/github.event_name == 'workflow_dispatch' \&\& //" "${work}/t/.github/workflows/release-indexer.yaml"
expect "a job that also runs for a push-started release (no event_name gate) is caught" 1 "${work}/t"

copy; sed -i "s/github.event_name == 'workflow_dispatch'/github.event_name != 'push'/" "${work}/t/.github/workflows/release-agent-sidecar.yaml"
expect "a condition that is not exactly the workflow_dispatch gate is caught" 1 "${work}/t"

copy; sed -i "s/needs.release.result == 'success' && //" "${work}/t/.github/workflows/release-agent-runtime.yaml"
expect "a job that runs after a failed release is caught" 1 "${work}/t"

copy; sed -i "s#github.ref == 'refs/heads/main'#true#" "${work}/t/.github/workflows/release-dashboard.yaml"
expect "a job that runs off main is caught" 1 "${work}/t"

copy; sed -i '/resume-chart:/,$ s/actions: write/contents: read/' "${work}/t/.github/workflows/release-moot-store.yaml"
expect "a job without actions: write is caught" 1 "${work}/t"

copy; sed -i 's#uses: ./.github/workflows/dispatch-chart.yaml#run: true#' "${work}/t/.github/workflows/release-mcp-bridge.yaml"
expect "a job that does not use the shared workflow is caught" 1 "${work}/t"

copy; sed -i 's/^  release:$/  build:/' "${work}/t/.github/workflows/release-fitness-runner.yaml"
expect "a workflow whose needed job is not named release is caught" 1 "${work}/t"

copy; sed -i 's#^    uses: ./.github/workflows/dispatch-chart.yaml$#    uses: ./.github/workflows/dispatch-chart.yaml\n    secrets: inherit#' "${work}/t/.github/workflows/release-harness-goose.yaml"
expect "a call that passes secrets is caught" 1 "${work}/t"

copy; sed -i 's#^    uses: ./.github/workflows/dispatch-chart.yaml$#    uses: ./.github/workflows/dispatch-chart.yaml\n    with:\n      x: y#' "${work}/t/.github/workflows/release-crew-liaison.yaml"
expect "a call that passes with: inputs is caught" 1 "${work}/t"

copy; sed -i 's/cancel-in-progress: false/cancel-in-progress: true/' "${work}/t/.github/workflows/release-chart.yaml"
expect "a chart group that cancels a running run is caught" 1 "${work}/t"

copy; sed -i 's/^    runs-on: homelab-runners$/    runs-on: homelab-runners\n    timeout-minutes: 90/' "${work}/t/.github/workflows/release-chart.yaml"
expect "a timeout on the chart job is caught" 1 "${work}/t"

copy; sed -i 's/^name: Release Indexer$/name: Release Indexer Renamed/' "${work}/t/.github/workflows/release-indexer.yaml"
expect "a listened-to workflow that no file carries is caught" 1 "${work}/t"

copy; sed -i "s/steps.plan.outputs.held == 'true' \&\& github.event_name != 'push'/steps.plan.outputs.held == 'true'/" "${work}/t/.github/workflows/release-chart.yaml"
expect "a held-chart report that also runs for a push is caught" 1 "${work}/t"

copy; sed -i "/A held chart waits for its component/,/^$/d" "${work}/t/.github/workflows/release-chart.yaml"
expect "a push-started hold with no notice is caught" 1 "${work}/t"

[ "$fails" -eq 0 ] || { echo "test-check-resume-chart: ${fails} of ${n} failed"; exit 1; }
echo "test-check-resume-chart: all ${n} passed"
