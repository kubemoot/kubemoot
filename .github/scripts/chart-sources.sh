#!/usr/bin/env bash
# The source trees an operator chart candidate is built from, in one place: the two chart
# directories and the install test, and the manifest lines that record their git trees in
# the candidate tag's message. release-operator-chart.sh records them and
# reconcile-candidates.sh compares them, so the two cannot drift apart. Source it.

CHART_DIR="operator/chart/kubemoot-operator"
DASH_DIR="dashboard/charts/kubemoot-dashboard"
TEST_DIR="test/quickstart"
TEST_SOURCE_KEY="release-test-source"

# chart_source_manifest COMMIT: the manifest lines naming the trees a chart built at COMMIT is
# made from. The install test (test/quickstart) is what Publish Release runs from the
# candidate's commit, so a change to it makes a new candidate. A tree without the directory
# records none.
chart_source_manifest() {
  echo "chart-source $(git rev-parse "$1:${CHART_DIR}")"
  echo "dashboard-source $(git rev-parse "$1:${DASH_DIR}")"
  echo "${TEST_SOURCE_KEY} $(git rev-parse -q --verify "$1:${TEST_DIR}" 2>/dev/null || echo none)"
}
