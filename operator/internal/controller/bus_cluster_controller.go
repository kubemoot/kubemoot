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
	"errors"
	"time"

	corev1 "k8s.io/api/core/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"

	"github.com/kubemoot/kubemoot/operator/internal/busacct"
)

// ClusterBusReconciler makes the KUBEMOOT account, its assets and the credentials of the cluster
// components as soon as the trust Secret exists, with or without a crew. The namespace reconciler
// reaches the same work only for a namespace that has a Crew or a Moot, so on a fresh install the
// placement service and the dashboard would wait for a credential that only a crew makes.
type ClusterBusReconciler struct {
	client.Client
	Bus *BusReconciler
	// Namespace is the operator's namespace, where the trust Secret lives.
	Namespace string
}

// Reconcile ensures the cluster account and the cluster component credentials. It is idempotent: on a
// cluster that has them it changes nothing, and it renews the short-lived credentials every busResync.
func (r *ClusterBusReconciler) Reconcile(ctx context.Context, _ ctrl.Request) (ctrl.Result, error) {
	err := r.Bus.ensureCluster(ctx)
	switch {
	case errors.Is(err, busacct.ErrNoTrust):
		// The trust Secret appearing triggers this again; the requeue is the safety net.
		return ctrl.Result{RequeueAfter: time.Minute}, nil
	case err != nil:
		logf.FromContext(ctx).Info("The cluster bus account is not ready", "error", err.Error())
		return ctrl.Result{RequeueAfter: 30 * time.Second}, nil
	}
	return ctrl.Result{RequeueAfter: busResync}, nil
}

// trustSecretOnly passes events of the trust Secret in the operator's namespace and no other object.
func trustSecretOnly(namespace string) predicate.Predicate {
	return predicate.NewPredicateFuncs(func(o client.Object) bool {
		return o.GetNamespace() == namespace && o.GetName() == busacct.TrustSecret
	})
}

// SetupWithManager watches the trust Secret. The informer's first list reports a Secret that already
// exists as a create event, so the reconcile also runs at startup.
func (r *ClusterBusReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&corev1.Secret{}, builder.WithPredicates(trustSecretOnly(r.Namespace),
			predicate.Funcs{GenericFunc: func(event.GenericEvent) bool { return false }})).
		Named("bus-cluster").
		Complete(r)
}
