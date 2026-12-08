#!/usr/bin/env bash
# A minimal healthy tree for fitness-fixtures-stay-in-the-sandbox: the four files the rule reads, each as small as it can be and
# keep the rule's anchors. A violation fixture builds this tree, then breaks one thing. Usage: healthy-tree.sh <root>
set -euo pipefail
root="$1"
mkdir -p "${root}/operator/pkg/fitnessscript" "${root}/operator/internal/controller" "${root}/operator/chart/kubemoot-operator/templates"
cat > "${root}/operator/chart/kubemoot-operator/templates/fitness-fixtures-rbac.yaml" <<'YAML'
rules:
- apiGroups: [""]
  resources: ["configmaps", "pods", "services"]
  verbs: ["create", "get"]
---
# fitness-bind
rules:
- apiGroups: ["rbac.authorization.k8s.io"]
  resources: ["clusterroles"]
  verbs: ["bind"]
  resourceNames: ["kubemoot-fitness-fixtures", "view"]
YAML
cat > "${root}/operator/pkg/fitnessscript/setup.go" <<'GO'
package fitnessscript

// fixture-kinds:begin
var fixtureKinds = map[string]string{
	"ConfigMap":  "v1",
	"Deployment": "apps/v1",
}

type manifestHead struct {
	Finalizers      []string `json:"finalizers"`
	OwnerReferences []any    `json:"ownerReferences"`
}

// fixture-kinds:end
GO
cat > "${root}/operator/internal/controller/fitness_setup_apply.go" <<'GO'
package controller

func applyFixture(ctx context.Context, c client.Client, sandbox string, m fitnessscript.SetupManifest) error {
	want, ok := fitnessscript.FixtureAPIVersion(obj.GetKind())
	_ = obj.GetFinalizers()
	_ = obj.GetOwnerReferences()
	obj.SetNamespace(sandbox)
	return c.Create(ctx, obj)
}
GO
cat > "${root}/operator/internal/controller/fitness_setup_wait.go" <<'GO'
package controller

func observeWait(ctx context.Context, c client.Client, sandbox string) error {
	return c.Get(ctx, key, obj)
}
GO
cat > "${root}/operator/internal/controller/fitness_setup.go" <<'GO'
package controller

func isSandboxOf(ns *corev1.Namespace, cf *CrewFitness) bool {
	return ns.Labels[labelFitnessSandbox] == valueTrue &&
		ns.Labels[labelFitnessTrial] == cf.Name && ns.Labels[labelFitnessTrialNamespace] == cf.Namespace
}

func (r *R) createSandbox(ctx context.Context) error {
	return r.Create(ctx, ns)
}

func (r *CrewFitnessReconciler) ensureReadBinding(ctx context.Context) error {
	if !r.sandboxReadRoleAllowed(role) {
		return errRole
	}
	return r.Create(ctx, binding)
}

func (r *R) releaseSandbox(ctx context.Context) error {
	if isSandboxOf(ns, cf) {
		return r.Delete(ctx, ns)
	}
	return r.Status().Update(ctx, cf)
}
GO
