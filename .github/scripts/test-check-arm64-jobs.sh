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

pin=0123456789abcdef0123456789abcdef01234567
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
    permissions:
      contents: read
    uses: kubemoot/release-actions/.github/workflows/build-arm64-image.yaml@${pin} # v1
    with:
      name: thing
      prepare: .github/scripts/arm64-prepare-go.sh
  index:
    needs: [build-image, build-image-arm64]
    if: github.ref == 'refs/heads/main'
    permissions:
      contents: read
    uses: kubemoot/release-actions/.github/workflows/index-arm64-image.yaml@${pin} # v1
    with:
      name: thing
      sha256: \${{ needs.build-image-arm64.outputs.sha256 }}
    secrets: inherit
YAML
}
rc() { bash "${here}/check-arm64-jobs.sh" "$@" >/dev/null 2>&1 && echo 0 || echo $?; }
out() { bash "${here}/check-arm64-jobs.sh" "$@" 2>&1 || true; }
# variant NAME SED_EXPRESSION: a broken copy of good.
variant() { good | sed -e "$2" > "${work}/$1.yaml"; }

good > "${work}/good.yaml"
check "a clean workflow passes" 0 "$(rc "${work}/good.yaml")"

variant hosted-here 's|^  build-image-arm64:|  build-image-arm64-copy:\n    runs-on: ubuntu-24.04-arm\n    steps:\n      - run: echo copy\n  build-image-arm64:|'
check "a job on a hosted arm64 runner here fails" 1 "$(rc "${work}/hosted-here.yaml")"
variant write-perm 's/      contents: read/      contents: write/'
check "a build call with write permission fails" 1 "$(rc "${work}/write-perm.yaml")"
variant extra-perm '0,/      contents: read/ s/      contents: read/      contents: read\n      id-token: write/'
check "a build call with an extra permission fails" 1 "$(rc "${work}/extra-perm.yaml")"
variant secrets-pass '0,/      prepare: / s|      prepare: .*|      prepare: x\n    secrets: inherit|'
check "a build call that passes secrets fails" 1 "$(rc "${work}/secrets-pass.yaml")"
variant secret-input 's|      prepare: .github/scripts/arm64-prepare-go.sh|      prepare: x\n      token: ${{ secrets.HARBOR_PASSWORD }}|'
check "a secret in the build inputs fails" 1 "$(rc "${work}/secret-input.yaml")"
variant registry-input 's|      prepare: .github/scripts/arm64-prepare-go.sh|      prepare: x\n      r: ${{ vars.REGISTRY }}|'
check "a registry value in the build inputs fails" 1 "$(rc "${work}/registry-input.yaml")"
variant unpinned "s|build-arm64-image.yaml@${pin} # v1|build-arm64-image.yaml@main|"
check "an unpinned build call fails" 1 "$(rc "${work}/unpinned.yaml")"
variant unpinned-index "s|index-arm64-image.yaml@${pin} # v1|index-arm64-image.yaml@v1|"
check "an unpinned index call fails" 1 "$(rc "${work}/unpinned-index.yaml")"
good | awk '/build-image-arm64:/ {a=1} /^  index:/ {a=0} a && /if: github.ref/ {next} {print}' > "${work}/arm-any-ref.yaml"
check "a build call on every ref fails" 1 "$(rc "${work}/arm-any-ref.yaml")"
variant index-any-ref "/^  index:/,\$ s|if: github.ref == 'refs/heads/main'|if: true|"
check "an index call on every ref fails" 1 "$(rc "${work}/index-any-ref.yaml")"
variant index-arm-only 's/needs: \[build-image, build-image-arm64\]/needs: [build-image-arm64]/'
check "an index that does not wait for the amd64 build fails" 1 "$(rc "${work}/index-arm-only.yaml")"
variant index-amd-only 's/needs: \[build-image, build-image-arm64\]/needs: [build-image]/'
check "an index that does not wait for the arm64 build fails" 1 "$(rc "${work}/index-amd-only.yaml")"
variant no-sha 's|      sha256: .*|      sha256: abc|'
check "an index without the archive's sha256 fails" 1 "$(rc "${work}/no-sha.yaml")"
variant no-inherit 's|    secrets: inherit||'
check "an index without the Harbor credentials fails" 1 "$(rc "${work}/no-inherit.yaml")"
good | awk '/^  index:/ {skip=1} !skip {print}' > "${work}/no-index.yaml"
check "a build call with no index call fails" 1 "$(rc "${work}/no-index.yaml")"
good | awk '/^  build-image-arm64:/ {skip=1} /^  index:/ {skip=0} !skip {print}' > "${work}/no-arm.yaml"
check "an index call with no build call fails" 1 "$(rc "${work}/no-arm.yaml")"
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
