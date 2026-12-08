/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

// fitness_setup_apply.go is the one place a fixture is written, as the sandbox's fixture identity. A scenario's SETUP applies Kubernetes
// objects to the sandbox namespace the operator made for the trial and to nowhere else: the parser has
// already refused a cluster-scoped kind, another namespace and any kind outside the fixture allowlist,
// and applyFixture checks again and forces the namespace, so a manifest cannot reach beyond the sandbox
// even if the parser were bypassed (ADL rule fitness-fixtures-stay-in-the-sandbox).
package controller

import (
	"context"
	stderrors "errors"
	"fmt"
	"strings"

	"k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"

	"github.com/kubemoot/kubemoot/operator/pkg/fitnessscript"
)

const (
	// labelFitnessFixture marks an object a scenario's setup applied.
	labelFitnessFixture = "kubemoot.ai/fitness-fixture"
	// fixtureFieldManager owns the fields a setup applies.
	fixtureFieldManager = "kubemoot-fitness-setup"
)

// errFixtureRefused marks a manifest the operator will not apply: it is a fault of the scenario, so the
// trial fails with the reason instead of retrying.
var errFixtureRefused = stderrors.New("the fixture is refused")

// decodeFixture reads a manifest, with the placeholder expanded, and refuses anything that is not an
// allowed namespaced fixture kind under its accepted apiVersion.
func decodeFixture(m fitnessscript.SetupManifest, sandbox string) (*unstructured.Unstructured, error) {
	body, err := yaml.YAMLToJSON([]byte(fitnessscript.ExpandSandbox(m.Raw, sandbox)))
	if err != nil {
		return nil, fmt.Errorf("%w: %s/%s is not valid YAML: %v", errFixtureRefused, m.Kind, m.Name, err)
	}
	obj := &unstructured.Unstructured{}
	if err := obj.UnmarshalJSON(body); err != nil {
		return nil, fmt.Errorf("%w: %s/%s: %v", errFixtureRefused, m.Kind, m.Name, err)
	}
	want, ok := fitnessscript.FixtureAPIVersion(obj.GetKind())
	if !ok || obj.GetAPIVersion() != want {
		return nil, fmt.Errorf("%w: %s %s is not an allowed fixture", errFixtureRefused, obj.GetAPIVersion(), obj.GetKind())
	}
	if len(obj.GetFinalizers()) > 0 || len(obj.GetOwnerReferences()) > 0 {
		return nil, fmt.Errorf("%w: %s/%s sets finalizers or ownerReferences", errFixtureRefused, obj.GetKind(), obj.GetName())
	}
	if ns := obj.GetNamespace(); ns != "" && ns != sandbox {
		return nil, fmt.Errorf("%w: %s/%s names namespace %q, outside the sandbox", errFixtureRefused, obj.GetKind(), obj.GetName(), ns)
	}
	return obj, nil
}

// applyFixture applies the manifest to the sandbox, which creates the object or, for one a step applied
// before, changes it: that is how a later step breaks what an earlier one built. The namespace is always the sandbox.
func applyFixture(ctx context.Context, c client.Client, sandbox string, m fitnessscript.SetupManifest) error {
	obj, err := decodeFixture(m, sandbox)
	if err != nil {
		return err
	}
	obj.SetNamespace(sandbox)
	labels := obj.GetLabels()
	if labels == nil {
		labels = map[string]string{}
	}
	labels[labelFitnessFixture] = valueTrue
	obj.SetLabels(labels)

	// Server-side apply creates the object or changes the one an earlier step applied, as kubectl apply
	// does: the manifest is the complete object a step wants, and what an earlier step set and this one
	// leaves out is removed.
	return c.Apply(ctx, client.ApplyConfigurationFromUnstructured(obj), client.FieldOwner(fixtureFieldManager), client.ForceOwnership)
}

// permanentFixtureError reports whether an apply failure is the scenario's fault (a refused or invalid
// manifest, a kind the cluster does not serve, an admission refusal), which a retry cannot fix. A
// Forbidden that is not the Pod Security admission is the fixture identity's RBAC, not yet in effect or
// missing: see rbacFixtureError.
func permanentFixtureError(err error) bool {
	return err != nil && (stderrors.Is(err, errFixtureRefused) || errors.IsInvalid(err) || errors.IsBadRequest(err) ||
		(errors.IsForbidden(err) && strings.Contains(err.Error(), "PodSecurity")) || meta.IsNoMatchError(err))
}

// rbacFixtureError reports whether an apply failed because the fixture identity may not do it: the
// binding made a moment ago is not in effect yet, or the chart's ClusterRole is missing.
func rbacFixtureError(err error) bool {
	return err != nil && errors.IsForbidden(err) && !permanentFixtureError(err)
}
