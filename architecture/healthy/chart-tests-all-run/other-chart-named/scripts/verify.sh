#!/usr/bin/env bash
set -euo pipefail
verify_chart() {
  helm lint operator/chart/kubemoot-operator
  # Every chart render test runs: a new operator/chart/test-*.sh needs no list entry.
  local t
  for t in operator/chart/test-*.sh; do
    "${t}"
  done
  vllm/charts/test-kubemoot-vllm.sh
}
