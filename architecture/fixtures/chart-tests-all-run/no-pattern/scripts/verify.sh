#!/usr/bin/env bash
set -euo pipefail
verify_chart() {
  helm lint operator/chart/kubemoot-operator
}
