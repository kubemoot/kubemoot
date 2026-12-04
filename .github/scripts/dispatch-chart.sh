#!/usr/bin/env bash
# Dispatches the operator chart release (release-chart.yaml) on main, once.
#
# Every component release workflow ends with a job that runs this when it was started by
# workflow_dispatch and succeeded on main (dispatch-chart.yaml). A release started with
# GITHUB_TOKEN (a forced release) raises no workflow_run event, so without this nothing would run
# the chart release after it. A release started by a push already starts the chart through
# workflow_run, so the job does not run for it: no chart run is doubled. (A release a person
# dispatches by hand raises workflow_run too, so that one chart run is doubled; the operator-chart
# concurrency group, cancel-in-progress: false, keeps a single pending run.) The chart run decides
# from the state: with another component still missing it holds and dispatches nothing new, and
# with every pin current it releases.
#
# Environment: GH_TOKEN (actions: write) and GH_REPO or GITHUB_REPOSITORY (OWNER/REPO).
# Exit status: 0 when it dispatched, 1 when GitHub refused (the release itself already succeeded;
# the failure shows red on this job, with the command that does it by hand). Tested by
# test-dispatch-chart.sh.
set -euo pipefail

repo="${GH_REPO:-${GITHUB_REPOSITORY:?GH_REPO or GITHUB_REPOSITORY must name the repository}}"
workflow="release-chart.yaml"

if ! gh workflow run "$workflow" --repo "$repo" --ref main; then
  echo "::error title=Operator chart not dispatched::Could not dispatch ${workflow} on main. Recover: gh workflow run ${workflow} --repo ${repo} --ref main"
  exit 1
fi
echo "::notice title=Operator chart dispatched::${workflow} was dispatched on main; it decides again from the tags whether every pin is current."
