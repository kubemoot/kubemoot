#!/usr/bin/env bash
# tier: short
# Tests for check-generated-files.sh against a synthetic repository holding the generated paths.
# Usage: bash .github/scripts/test-check-generated-files.sh   (exit 0 = all passed)
set -euo pipefail

script="$(cd "$(dirname "$0")" && pwd)/check-generated-files.sh"
work="$(mktemp -d)"
trap 'rm -rf "${work}"' EXIT
cd "${work}"
git init -q .
git config user.email t@t
git config user.name t
mkdir -p operator/config/crd/bases operator/chart/kubemoot-operator/crds operator/chart/kubemoot-operator/templates operator/config/rbac operator/api/v1alpha1
echo crd > operator/config/crd/bases/a.yaml
echo crd > operator/chart/kubemoot-operator/crds/a.yaml
echo role > operator/config/rbac/role.yaml
echo role > operator/chart/kubemoot-operator/templates/rbac.yaml
echo "package v1alpha1" > operator/api/v1alpha1/zz_generated.deepcopy.go
git add -A && git commit -qm init

failures=0
# expect NAME WANT: run the script; WANT is its exit code.
expect() {
  local got=0
  bash "${script}" >"${work}/out.txt" 2>&1 || got=$?
  if [ "$2" = "${got}" ]; then echo "ok   $1"; else echo "FAIL $1: want exit $2 got ${got}"; sed 's/^/     /' "${work}/out.txt"; failures=$((failures + 1)); fi
}

expect "committed generated files pass" 0
echo changed >> operator/config/crd/bases/a.yaml; echo changed >> operator/chart/kubemoot-operator/crds/a.yaml
expect "uncommitted CRD regeneration fails" 1
git checkout -q -- .
echo changed >> operator/api/v1alpha1/zz_generated.deepcopy.go
expect "uncommitted deepcopy change fails" 1
git checkout -q -- .
echo extra > operator/config/crd/bases/b.yaml
expect "a new untracked CRD fails" 1
rm operator/config/crd/bases/b.yaml
echo drift >> operator/chart/kubemoot-operator/crds/a.yaml
git commit -qam drift
expect "chart crds differing from config/crd/bases fails" 1
git reset -q --hard HEAD~1
expect "reverted drift passes" 0
cd operator/api
expect "runs from a subdirectory" 0
cd "${work}"

[ "${failures}" -eq 0 ] || { echo "${failures} failed"; exit 1; }
echo "all passed"
