#!/usr/bin/env bash
# Tests for check-arm64-jobs.sh against fixture workflows: a clean one, each rule broken in
# turn, and the repository's own workflows.
# Usage: bash .github/scripts/test-check-arm64-jobs.sh   (exit 0 = all passed)
# shellcheck disable=SC2016 # the fixtures hold ${{ }} and ${...} text that must not expand
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
root="$(cd "${here}/../.." && pwd)"
failures=0
check() {
  if [ "$2" = "$3" ]; then echo "ok   $1"; else echo "FAIL $1: want [$2] got [$3]"; failures=$((failures + 1)); fi
}
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

pin=3d3c42e5aac5ba805825da76410c181273ba90b1
# good: the workflow all the broken ones start from.
good() {
  cat <<YAML
name: Build
on: {workflow_call: {}}
jobs:
  build-image:
    runs-on: homelab-runners
    steps:
      - run: echo amd64
  build-image-arm64:
    if: github.ref == 'refs/heads/main'
    runs-on: ubuntu-24.04-arm
    permissions:
      contents: read
    steps:
      - uses: actions/checkout@${pin} # v7.0.1
      - uses: ./.github/actions/arm64-tools
      - run: echo build
  index:
    needs: [build-image, build-image-arm64]
    if: github.ref == 'refs/heads/main'
    runs-on: homelab-runners
    steps:
      - run: echo index
YAML
}
rc() { bash "${here}/check-arm64-jobs.sh" "$@" >/dev/null 2>&1 && echo 0 || echo $?; }
out() { bash "${here}/check-arm64-jobs.sh" "$@" 2>&1 || true; }
# variant NAME SED_EXPRESSION: a broken copy of good.
variant() { good | sed -e "$2" > "${work}/$1.yaml"; }

good > "${work}/good.yaml"
check "a clean workflow passes" 0 "$(rc "${work}/good.yaml")"

variant wrong-runner 's/runs-on: ubuntu-24.04-arm/runs-on: ubuntu-latest/'
check "an arm64 job on another runner fails" 1 "$(rc "${work}/wrong-runner.yaml")"
variant homelab-arm 's/runs-on: ubuntu-24.04-arm/runs-on: homelab-runners/'
check "an arm64 job on the homelab runner fails" 1 "$(rc "${work}/homelab-arm.yaml")"
variant write-perm 's/      contents: read/      contents: write/'
check "an arm64 job with write permission fails" 1 "$(rc "${work}/write-perm.yaml")"
variant extra-perm 's/      contents: read/      contents: read\n      id-token: write/'
check "an arm64 job with an extra permission fails" 1 "$(rc "${work}/extra-perm.yaml")"
variant secret 's|      - run: echo build|      - run: echo ${{ secrets.HARBOR_PASSWORD }}|'
check "a secret in the arm64 job fails" 1 "$(rc "${work}/secret.yaml")"
variant registry 's|      - run: echo build|      - run: crane auth login reg|'
check "a registry login in the arm64 job fails" 1 "$(rc "${work}/registry.yaml")"
variant registry-var 's|      - run: echo build|      - run: echo ${{ vars.REGISTRY }}|'
check "a registry variable in the arm64 job fails" 1 "$(rc "${work}/registry-var.yaml")"
variant unpinned "s|actions/checkout@${pin} # v7.0.1|actions/checkout@v7|"
check "an unpinned action in the arm64 job fails" 1 "$(rc "${work}/unpinned.yaml")"
check "the finding names the action" 1 "$(out "${work}/unpinned.yaml" | grep -c 'actions/checkout@v7')"
good | awk '/build-image-arm64:/ {a=1} a && /if: github.ref/ {next} {print}' > "${work}/arm-any-ref.yaml"
check "an arm64 job on every ref fails" 1 "$(rc "${work}/arm-any-ref.yaml")"
variant index-arm-only 's/needs: \[build-image, build-image-arm64\]/needs: [build-image-arm64]/'
check "an index that does not wait for the amd64 build fails" 1 "$(rc "${work}/index-arm-only.yaml")"
variant index-amd-only 's/needs: \[build-image, build-image-arm64\]/needs: [build-image]/'
check "an index that does not wait for the arm64 build fails" 1 "$(rc "${work}/index-amd-only.yaml")"
variant index-hosted '/^  index:/,$ s/runs-on: homelab-runners/runs-on: ubuntu-24.04-arm/'
check "an index on a hosted runner fails" 1 "$(rc "${work}/index-hosted.yaml")"
good | awk '/^  index:/ {skip=1} !skip {print}' > "${work}/no-index.yaml"
check "an arm64 job with no index job fails" 1 "$(rc "${work}/no-index.yaml")"
good | awk '/^  build-image-arm64:/ {skip=1} /^  index:/ {skip=0} !skip {print}' > "${work}/no-arm.yaml"
check "an index job with no arm64 job fails" 1 "$(rc "${work}/no-arm.yaml")"
printf 'name: Plain\non: push\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo hi\n' > "${work}/plain.yaml"
check "a workflow with neither job is clean" 0 "$(rc "${work}/plain.yaml")"
check "a missing file is an error" 64 "$(rc "${work}/nowhere.yaml")"

# The Go caller: the test job and the arm64 inputs must describe one build.
go_caller() { # go_caller MODULE PACKAGE VERSION_VAR TESTLINE WORKDIR
  cat <<YAML
name: CI
jobs:
  test:
    runs-on: homelab-runners
    steps:
      - name: Build the static binary
        working-directory: $5
        run: $4
  build-image:
    uses: ./.github/workflows/build-go-binary-image.yaml
    with:
      name: thing
      binary: thing-bin
      module: $1
      package: $2
$( [ -z "$3" ] || echo "      version-var: $3" )
YAML
}
go_caller thing ./cmd/thing/ "" '../.github/scripts/go-build-static.sh thing-bin ./cmd/thing/' thing > "${work}/go-ok.yaml"
check "a Go caller whose build matches its inputs passes" 0 "$(rc "${work}/go-ok.yaml")"
go_caller thing ./cmd/thing/ a/b.Version '../.github/scripts/go-build-static.sh --x "a/b.Version=${GITHUB_SHA::8}" thing-bin ./cmd/thing/' thing > "${work}/go-stamp.yaml"
check "a stamped Go caller that matches passes" 0 "$(rc "${work}/go-stamp.yaml")"
go_caller thing ./cmd/other/ "" '../.github/scripts/go-build-static.sh thing-bin ./cmd/thing/' thing > "${work}/go-pkg.yaml"
check "a different package fails" 1 "$(rc "${work}/go-pkg.yaml")"
go_caller other ./cmd/thing/ "" '../.github/scripts/go-build-static.sh thing-bin ./cmd/thing/' thing > "${work}/go-mod.yaml"
check "a different module fails" 1 "$(rc "${work}/go-mod.yaml")"
go_caller thing ./cmd/thing/ a/b.Version '../.github/scripts/go-build-static.sh thing-bin ./cmd/thing/' thing > "${work}/go-nostamp.yaml"
check "a stamp only the arm64 job applies fails" 1 "$(rc "${work}/go-nostamp.yaml")"
go_caller thing ./cmd/thing/ "" '../.github/scripts/go-build-static.sh --x "a/b.Version=${GITHUB_SHA::8}" thing-bin ./cmd/thing/' thing > "${work}/go-extra-stamp.yaml"
check "a stamp only the test job applies fails" 1 "$(rc "${work}/go-extra-stamp.yaml")"
go_caller thing ./cmd/thing/ "" '../.github/scripts/go-build-static.sh other-bin ./cmd/thing/' thing > "${work}/go-bin.yaml"
check "a different binary name fails" 1 "$(rc "${work}/go-bin.yaml")"

# The repository's own workflows.
check "the repository's workflows are clean" 0 "$(cd "$root" && rc)"

[ "$failures" -eq 0 ] || { echo "${failures} failed"; exit 1; }
echo "all check-arm64-jobs tests passed"
