#!/usr/bin/env bash
# Fails when the operator's generated files (CRDs, their chart copy, the manager role and its
# chart copy, zz_generated.deepcopy.go) differ from what is committed. Run it after `make
# manifests generate` (the operator's test targets run both): generated files are committed by
# the developer and CI only checks them, never commits. `make -C operator verify` and the
# operator-checks action both run it.
#
# Usage: .github/scripts/check-generated-files.sh   (exit 0 = in sync, 1 = drift)
set -euo pipefail

cd "$(git rev-parse --show-toplevel)"

GENERATED=(operator/config/crd/bases operator/chart/kubemoot-operator/crds
           operator/config/rbac/role.yaml operator/chart/kubemoot-operator/templates/rbac.yaml
           operator/api/v1alpha1/zz_generated.deepcopy.go)

drift="$(git status --porcelain -- "${GENERATED[@]}")"
if ! crds="$(diff -rq operator/config/crd/bases operator/chart/kubemoot-operator/crds)"; then
  drift="${drift}"$'\n'"chart crds/ differs from config/crd/bases (stale or extra file?):"$'\n'"${crds}"
fi
if [ -z "${drift}" ]; then
  echo "Generated files match the API types"
  exit 0
fi
echo "::error::Generated CRDs, RBAC, or deepcopy are out of sync with operator/api. Run 'cd operator && make manifests generate' and commit the result."
echo "${drift}"
git diff --stat -- "${GENERATED[@]}"
exit 1
