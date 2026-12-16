/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package recruitintake

import (
	"context"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/pkg/crewscope"
)

// Reconciler follows the recruit stream of each live crew and lets go of a crew that is gone. A crew's creation is
// the event that starts the following: no clock decides when a crew is looked for.
type Reconciler struct {
	client.Client
	Intake *Intake
}

// Reconcile follows the crew, or forgets it.
func (r *Reconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	scope, err := crewscope.New(req.Namespace, req.Name)
	if err != nil {
		return ctrl.Result{}, nil // a name that is not a subject token has no stream
	}
	crew := &kubemootv1alpha1.Crew{}
	if err := r.Get(ctx, req.NamespacedName, crew); err != nil {
		if apierrors.IsNotFound(err) {
			r.Intake.Forget(scope)
			return ctrl.Result{}, nil
		}
		return ctrl.Result{}, err
	}
	if !crew.DeletionTimestamp.IsZero() {
		r.Intake.Forget(scope)
		return ctrl.Result{}, nil
	}
	return ctrl.Result{}, r.Intake.Follow(ctx, scope)
}

// SetupWithManager registers the reconciler on Crews.
func (r *Reconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).Named("recruit-intake").For(&kubemootv1alpha1.Crew{}).Complete(r)
}
