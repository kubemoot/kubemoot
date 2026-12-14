/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package controller

import (
	"context"

	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// reconcileOwners makes the Moot the owner of the crew, and a sub-crew's parent crew its second
// owner, so the crew goes when either does. A parent that does not exist leaves the crew owned by the
// Moot alone: nothing is ever deleted for a missing parent.
func (r *CrewReconciler) reconcileOwners(ctx context.Context, crew *kubemootv1alpha1.Crew, moot *kubemootv1alpha1.Moot) error {
	before := append([]metav1.OwnerReference(nil), crew.OwnerReferences...)
	if err := controllerutil.SetOwnerReference(moot, crew, r.Scheme); err != nil {
		return err
	}
	parent, err := r.parentCrew(ctx, crew)
	if err != nil {
		return err
	}
	if parent != nil {
		if err := controllerutil.SetOwnerReference(parent, crew, r.Scheme); err != nil {
			return err
		}
	}
	if equality.Semantic.DeepEqual(before, crew.OwnerReferences) {
		return nil
	}
	return r.Update(ctx, crew)
}

// parentCrew is the crew that formed this one, or nil when it names none, names itself, or is gone.
func (r *CrewReconciler) parentCrew(ctx context.Context, crew *kubemootv1alpha1.Crew) (*kubemootv1alpha1.Crew, error) {
	if crew.Spec.Lifecycle == nil || crew.Spec.Lifecycle.Parent == "" || crew.Spec.Lifecycle.Parent == crew.Name {
		return nil, nil
	}
	parent := &kubemootv1alpha1.Crew{}
	err := r.Get(ctx, types.NamespacedName{Namespace: crew.Namespace, Name: crew.Spec.Lifecycle.Parent}, parent)
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil || !parent.DeletionTimestamp.IsZero() {
		return nil, err
	}
	return parent, nil
}
