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
	"sort"

	"k8s.io/apimachinery/pkg/api/equality"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/predicate"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

const mootFinalizer = "kubemoot.ai/moot-finalizer"

// mootNotYetWiredMessage is what a condition says while nothing acts on its section.
const mootNotYetWiredMessage = "nothing acts on this section of the Moot yet"

// mootConditionTypes are the conditions a Moot reports, in the order they are listed.
var mootConditionTypes = []string{
	kubemootv1alpha1.MootConditionReady,
	kubemootv1alpha1.MootConditionAuthentication,
	kubemootv1alpha1.MootConditionStore,
	kubemootv1alpha1.MootConditionBus,
}

// MootReconciler reconciles status only: it lists the namespace's Crews, reports a condition
// for each section of the Moot, and holds the finalizer. It changes nothing a Crew does; a
// namespace with no Moot, or a Moot nothing reads yet, runs on the built-in defaults.
type MootReconciler struct {
	client.Client
}

// +kubebuilder:rbac:groups=kubemoot.ai,resources=moots,verbs=get;list;watch;update;patch
// +kubebuilder:rbac:groups=kubemoot.ai,resources=moots/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=kubemoot.ai,resources=moots/finalizers,verbs=update
// +kubebuilder:rbac:groups=kubemoot.ai,resources=crews,verbs=get;list;watch

// Reconcile brings a Moot's status up to date.
func (r *MootReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	moot := &kubemootv1alpha1.Moot{}
	if err := r.Get(ctx, req.NamespacedName, moot); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	if !moot.DeletionTimestamp.IsZero() {
		return ctrl.Result{}, r.finalize(ctx, moot)
	}

	if !controllerutil.ContainsFinalizer(moot, mootFinalizer) {
		if err := addFinalizer(ctx, r.Client, moot, mootFinalizer); err != nil {
			return ctrl.Result{}, client.IgnoreNotFound(err)
		}
	}

	return ctrl.Result{}, r.updateStatus(ctx, moot)
}

// finalize is the cleanup hook of a deleted Moot. There is nothing to clean up yet: the store
// is not wired, and retainOnDelete (default true) keeps whatever it will hold. The store piece
// acts here, before the finalizer is removed. Deleting a Moot never waits for its Crews, so a
// namespace being deleted always converges.
func (r *MootReconciler) finalize(ctx context.Context, moot *kubemootv1alpha1.Moot) error {
	if !controllerutil.ContainsFinalizer(moot, mootFinalizer) {
		return nil
	}
	return client.IgnoreNotFound(removeFinalizer(ctx, r.Client, moot, mootFinalizer))
}

// updateStatus writes the observed generation, the namespace's Crews and the conditions, and
// only when they differ from what is stored.
func (r *MootReconciler) updateStatus(ctx context.Context, moot *kubemootv1alpha1.Moot) error {
	crews, err := r.listCrews(ctx, moot.Namespace)
	if err != nil {
		return err
	}
	base := moot.DeepCopy()
	moot.Status.ObservedGeneration = moot.Generation
	moot.Status.Crews = crews
	setMootConditions(moot)
	if equality.Semantic.DeepEqual(base.Status, moot.Status) {
		return nil
	}
	return client.IgnoreNotFound(r.Status().Patch(ctx, moot, client.MergeFrom(base)))
}

// listCrews returns the namespace's Crews by name. Every Crew is standing today.
func (r *MootReconciler) listCrews(ctx context.Context, namespace string) ([]kubemootv1alpha1.MootCrewStatus, error) {
	list := &kubemootv1alpha1.CrewList{}
	if err := r.List(ctx, list, client.InNamespace(namespace)); err != nil {
		return nil, err
	}
	crews := make([]kubemootv1alpha1.MootCrewStatus, 0, len(list.Items))
	for i := range list.Items {
		if !list.Items[i].DeletionTimestamp.IsZero() {
			continue
		}
		crews = append(crews, kubemootv1alpha1.MootCrewStatus{
			Name:     list.Items[i].Name,
			Lifetime: kubemootv1alpha1.MootCrewLifetimeStanding,
		})
	}
	sort.Slice(crews, func(i, j int) bool { return crews[i].Name < crews[j].Name })
	return crews, nil
}

// setMootConditions sets every condition Unknown with reason NotYetWired. A section's piece
// replaces its entry here when it lands.
func setMootConditions(moot *kubemootv1alpha1.Moot) {
	for _, t := range mootConditionTypes {
		meta.SetStatusCondition(&moot.Status.Conditions, metav1.Condition{
			Type:               t,
			Status:             metav1.ConditionUnknown,
			Reason:             kubemootv1alpha1.MootReasonNotYetWired,
			Message:            mootNotYetWiredMessage,
			ObservedGeneration: moot.Generation,
		})
	}
}

// mootForCrew maps a Crew event to the namespace's Moot, whether or not one exists: a missing
// Moot reconciles to nothing.
func mootForCrew(_ context.Context, obj client.Object) []ctrl.Request {
	return []ctrl.Request{{NamespacedName: types.NamespacedName{
		Namespace: obj.GetNamespace(),
		Name:      kubemootv1alpha1.MootName,
	}}}
}

// crewListChanged passes the Crew events that change a Moot's status: a Crew appearing or
// going, and a Crew starting to delete. Anything else on a Crew, its status above all, leaves
// the list as it was.
var crewListChanged = predicate.Funcs{
	CreateFunc: func(event.CreateEvent) bool { return true },
	DeleteFunc: func(event.DeleteEvent) bool { return true },
	UpdateFunc: func(e event.UpdateEvent) bool {
		return e.ObjectOld.GetDeletionTimestamp().IsZero() != e.ObjectNew.GetDeletionTimestamp().IsZero()
	},
	GenericFunc: func(event.GenericEvent) bool { return false },
}

// SetupWithManager wires the controller and the Crew watch that keeps the list current.
func (r *MootReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&kubemootv1alpha1.Moot{}).
		Watches(&kubemootv1alpha1.Crew{}, handler.EnqueueRequestsFromMapFunc(mootForCrew),
			builder.WithPredicates(crewListChanged)).
		Named("moot").
		Complete(r)
}
