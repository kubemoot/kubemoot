#!/usr/bin/env bash
# The generator (a stand-in Makefile) writes something other than what is committed.
set -euo pipefail
source "$(dirname "$0")/../../git-helper.sh"
git_init "$1"
mkdir -p operator/config/crd/bases operator/chart/kubemoot-operator/crds operator/config/rbac operator/chart/kubemoot-operator/templates operator/api/v1alpha1
echo "committed" | tee operator/config/crd/bases/a.yaml operator/chart/kubemoot-operator/crds/a.yaml >/dev/null
echo "rules: []" > operator/config/rbac/role.yaml
echo "rules: []" > operator/chart/kubemoot-operator/templates/rbac.yaml
echo "package v1alpha1" > operator/api/v1alpha1/zz_generated.deepcopy.go
printf 'manifests:\n\techo regenerated > config/crd/bases/a.yaml\n\ngenerate:\n\t@true\n' > operator/Makefile
git_commit "chore: fixture"
