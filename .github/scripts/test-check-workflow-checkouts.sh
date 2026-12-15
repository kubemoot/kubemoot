#!/usr/bin/env bash
# Tests check-workflow-checkouts.sh: a checkout into the workspace root after a checkout into a path
# deletes that path; every other order is fine. The last case runs the check on this repository's
# own workflows, so the Quickstart's ".ci" failure cannot come back.
# Usage: bash .github/scripts/test-check-workflow-checkouts.sh   (exit 0 = all passed)
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
script="${here}/check-workflow-checkouts.sh"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
failures=0
check() { if [ "$2" = "$3" ]; then echo "ok   $1"; else echo "FAIL $1: want [$2] got [$3]"; failures=$((failures + 1)); fi; }

# workflow NAME STEPS: a workflow file with one job (a) whose steps are STEPS.
checkout='actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1'
workflow() {
  printf 'name: t\non: push\njobs:\n  a:\n    runs-on: ubuntu-latest\n    steps:\n%s\n' "$2" > "${work}/$1.yaml"
}
status() { bash "$script" "${work}/$1.yaml" >"${work}/out" 2>&1 && echo 0 || echo "$?"; }

workflow bad "      - name: Scripts
        uses: ${checkout}
        with:
          path: .ci
      - name: Release
        uses: ${checkout}
        with:
          clean: false"
check "a root checkout after a path checkout fails (clean: false does not help)" "1" "$(status bad)"
check "the finding names the job, the step and the path" "1" "$(grep -c 'job a: step "Release" checks out into the workspace root after a checkout into .ci' "${work}/out")"

workflow dot "      - uses: ${checkout}
        with:
          path: .ci
      - name: Root as dot
        uses: ${checkout}
        with:
          path: ./"
check "path ./ is the root too" "1" "$(status dot)"

workflow root-first "      - uses: ${checkout}
      - uses: ${checkout}
        with:
          path: .ci"
check "the root first, then a path, is fine" "0" "$(status root-first)"

workflow two-paths "      - uses: ${checkout}
        with:
          path: .ci
      - uses: ${checkout}
        with:
          path: release"
check "two paths are fine" "0" "$(status two-paths)"

workflow no-checkout "      - run: echo hello"
check "a job with no checkout is fine" "0" "$(status no-checkout)"

printf 'name: t\non: push\njobs:\n  a:\n    runs-on: x\n    steps:\n      - uses: %s\n        with:\n          path: .ci\n  b:\n    runs-on: x\n    steps:\n      - uses: %s\n' "$checkout" "$checkout" > "${work}/jobs.yaml"
check "another job's path checkout does not count" "0" "$(status jobs)"

workflow other-action "      - uses: ${checkout}
        with:
          path: .ci
      - uses: actions/download-artifact@9000827ccba6bdab643e8b6fd33ac0654aef8333
        with:
          name: x"
check "an action that is not a checkout is ignored" "0" "$(status other-action)"

printf 'name: t\non: push\njobs:\n  uses_only:\n    uses: ./.github/workflows/x.yaml\n' > "${work}/call.yaml"
check "a job that calls a workflow has no steps and is fine" "0" "$(status call)"
check "a missing file is a usage error" "64" "$(bash "$script" "${work}/none.yaml" >/dev/null 2>&1 && echo 0 || echo "$?")"

check "this repository's workflows pass" "0" "$(cd "${here}/../.." && bash "$script" >/dev/null 2>&1 && echo 0 || echo "$?")"

[ "$failures" -eq 0 ] || { echo "${failures} failed"; exit 1; }
echo "all passed"
