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
	"fmt"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// How a Moot owns its namespace. The operator creates the namespace with two labels, and deletes a
// namespace only when both are present and name this Moot: app.kubernetes.io/managed-by=kubemoot and
// kubemoot.ai/moot=<Moot name>. An explicitly adopted namespace gets both labels when it is adopted.
// No owner reference is used: one rule (the labels) covers a created and an adopted namespace, and a
// Moot's deletion stays an ordered step of its finalizer rather than the garbage collector's.
const (
	// mootNamespaceManagedBy is the value of app.kubernetes.io/managed-by on a namespace a Moot owns. It is
	// not managedByValue ("kubemoot-operator", the operator's mark on the objects it makes): a namespace
	// labelled by the operator for a crew is not thereby a Moot's.
	mootNamespaceManagedBy = "kubemoot"

	// Reasons of the NamespaceAvailable condition.
	reasonNamespaceCreated     = "Created"
	reasonNamespaceAdopted     = "Adopted"
	reasonNamespaceUsed        = "Used"
	reasonNamespaceInvalidName = "InvalidName"
	reasonNamespaceExists      = "AlreadyExists"
	reasonNamespaceOwned       = "OwnedByAnotherMoot"
	reasonNamespaceTerminating = "Terminating"
	reasonNamespaceProtected   = "Protected"
	reasonNamespaceFailed      = "Failed"
	// reasonNamespaceUnavailable is the Ready reason of a Moot with no namespace to run in.
	reasonNamespaceUnavailable = "NamespaceUnavailable"
)

// annoDeletedBy is the annotation a client may put on a Moot before deleting it to say who deleted
// it. The API server does not record the requester on the object, so the deletion event says
// "unknown" without it; the cluster's audit log always has the request.
const annoDeletedBy = "kubemoot.ai/deleted-by"

// resolveMootNamespace is the namespace a pattern names for a Moot: the one * replaced by the Moot's
// name. The result must be a valid namespace name.
func resolveMootNamespace(pattern, mootName string) (string, error) {
	if strings.Count(pattern, "*") != 1 {
		return "", fmt.Errorf("namespace pattern %q needs exactly one *", pattern)
	}
	ns := strings.Replace(pattern, "*", mootName, 1)
	if errs := validation.IsDNS1123Label(ns); len(errs) > 0 {
		return "", fmt.Errorf("namespace %q (pattern %q, Moot %q) is not a namespace name: %s", ns, pattern, mootName, strings.Join(errs, "; "))
	}
	return ns, nil
}

// mootPattern is the pattern a Moot names its namespace by: its own, else the install default.
func (r *MootReconciler) mootPattern(moot *kubemootv1alpha1.Moot) string {
	if moot.Spec.NamespacePattern != "" {
		return moot.Spec.NamespacePattern
	}
	return r.ConfigCache.GetMootNamespacePattern()
}

// ownsNamespaceLabels reports whether a namespace carries both labels naming the Moot. It is the only
// test that allows a Moot to delete a namespace.
func ownsNamespaceLabels(ns *corev1.Namespace, mootName string) bool {
	return ns.Labels[labelManagedBy] == mootNamespaceManagedBy && ns.Labels[kubemootv1alpha1.MootNamespaceLabel] == mootName
}

// isKubernetesSystemNamespace reports whether the namespace is one of the cluster's own (kube-system,
// kube-public, kube-node-lease), which a Moot never owns. default and the operator's namespace may hold
// crews and so may be adopted, but they are never deleted (isProtectedNamespace).
func isKubernetesSystemNamespace(name string) bool {
	return systemNamespaces[name] && name != defaultNamespace
}

// markMootNamespace puts both ownership labels on a namespace.
func markMootNamespace(ns *corev1.Namespace, mootName string) {
	if ns.Labels == nil {
		ns.Labels = map[string]string{}
	}
	ns.Labels[labelManagedBy] = mootNamespaceManagedBy
	ns.Labels[kubemootv1alpha1.MootNamespaceLabel] = mootName
}

// reconcileNamespace makes the Moot's namespace exist and records it in status. It returns false,
// with NamespaceAvailable=False saying why, when the Moot may not have it: the pattern is not a
// namespace name, the namespace exists and the Moot did not create it and may not adopt it, another
// Moot owns it, or it is being deleted. Once status.namespace is set it is never recomputed, so a
// changed install default moves nothing.
func (r *MootReconciler) reconcileNamespace(ctx context.Context, moot *kubemootv1alpha1.Moot) (bool, error) {
	name, err := r.namespaceName(moot)
	if err != nil {
		r.namespaceUnavailable(moot, reasonNamespaceInvalidName, err.Error())
		return false, nil
	}
	ns := &corev1.Namespace{}
	err = r.Get(ctx, types.NamespacedName{Name: name}, ns)
	switch {
	case apierrors.IsNotFound(err):
		return r.createNamespace(ctx, moot, name)
	case err != nil:
		return false, err
	case !ns.DeletionTimestamp.IsZero():
		r.namespaceUnavailable(moot, reasonNamespaceTerminating, fmt.Sprintf("Namespace %q is being deleted; the Moot takes it when it is gone.", name))
		return false, nil
	}
	return r.claimNamespace(ctx, moot, ns)
}

// namespaceName is the namespace the Moot owns: the one recorded in status, else the pattern's result.
func (r *MootReconciler) namespaceName(moot *kubemootv1alpha1.Moot) (string, error) {
	if moot.Status.Namespace != "" {
		return moot.Status.Namespace, nil
	}
	return resolveMootNamespace(r.mootPattern(moot), moot.Name)
}

func (r *MootReconciler) namespaceUnavailable(moot *kubemootv1alpha1.Moot, reason, message string) {
	setMootCondition(moot, kubemootv1alpha1.MootConditionNamespaceAvailable, metav1.ConditionFalse, reason, message)
	setMootCondition(moot, kubemootv1alpha1.MootConditionReady, metav1.ConditionFalse, reasonNamespaceUnavailable, message)
}

func (r *MootReconciler) namespaceOwned(moot *kubemootv1alpha1.Moot, name string, origin kubemootv1alpha1.MootNamespaceOrigin) {
	moot.Status.Namespace, moot.Status.NamespaceOrigin = name, origin
	reason, verb := reasonNamespaceCreated, "created"
	switch origin {
	case kubemootv1alpha1.MootNamespaceAdopted:
		reason, verb = reasonNamespaceAdopted, "adopted"
	case kubemootv1alpha1.MootNamespaceUsed:
		reason, verb = reasonNamespaceUsed, "uses and never deletes"
	}
	setMootCondition(moot, kubemootv1alpha1.MootConditionNamespaceAvailable, metav1.ConditionTrue, reason,
		fmt.Sprintf("The Moot owns namespace %q, which it %s.", name, verb))
}

func (r *MootReconciler) createNamespace(ctx context.Context, moot *kubemootv1alpha1.Moot, name string) (bool, error) {
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: name}}
	markMootNamespace(ns, moot.Name)
	if err := r.Create(ctx, ns); err != nil {
		if apierrors.IsAlreadyExists(err) {
			return false, err // read again on the retry: the namespace is not ours to assume
		}
		setMootCondition(moot, kubemootv1alpha1.MootConditionNamespaceAvailable, metav1.ConditionFalse, reasonNamespaceFailed, err.Error())
		return false, err
	}
	logf.FromContext(ctx).Info("Created the Moot's namespace", "moot", moot.Name, "namespace", name)
	r.namespaceOwned(moot, name, kubemootv1alpha1.MootNamespaceCreated)
	return true, nil
}

// isDefaultMoot reports whether the operator made the Moot as a namespace's default Moot (the label
// kubemoot.ai/made-by=operator). A default Moot uses the namespace its crews are in and never deletes it.
func isDefaultMoot(moot *kubemootv1alpha1.Moot) bool {
	return moot.Labels[labelMadeBy] == madeByOperatorValue
}

// labelledOrigin is how a Moot came to own a namespace that already carries its ownership label, from
// status, or, when a status write was lost, from the labels and the Moot: only both labels make a namespace
// the Moot's to delete.
func labelledOrigin(moot *kubemootv1alpha1.Moot, ns *corev1.Namespace) kubemootv1alpha1.MootNamespaceOrigin {
	switch {
	case moot.Status.NamespaceOrigin != "":
		return moot.Status.NamespaceOrigin
	case !ownsNamespaceLabels(ns, moot.Name):
		return kubemootv1alpha1.MootNamespaceUsed
	case moot.Spec.AdoptNamespace:
		return kubemootv1alpha1.MootNamespaceAdopted
	}
	return kubemootv1alpha1.MootNamespaceCreated
}

// claimNamespace decides what to do with a namespace that exists. A namespace carrying this Moot's
// label is the Moot's already (a restart, or a status write that was lost). A Kubernetes system namespace
// and one another Moot owns are never taken. A default Moot uses the namespace its crews are in. Any other
// Moot takes it only when spec.adoptNamespace says so.
func (r *MootReconciler) claimNamespace(ctx context.Context, moot *kubemootv1alpha1.Moot, ns *corev1.Namespace) (bool, error) {
	owner := ns.Labels[kubemootv1alpha1.MootNamespaceLabel]
	switch {
	case owner == moot.Name:
		r.namespaceOwned(moot, ns.Name, labelledOrigin(moot, ns))
		return true, nil
	case isKubernetesSystemNamespace(ns.Name):
		r.namespaceUnavailable(moot, reasonNamespaceProtected,
			fmt.Sprintf("Namespace %q is a Kubernetes system namespace: a Moot never owns it.", ns.Name))
		return false, nil
	case owner != "":
		r.namespaceUnavailable(moot, reasonNamespaceOwned, fmt.Sprintf("Namespace %q belongs to Moot %q.", ns.Name, owner))
		return false, nil
	case isDefaultMoot(moot):
		return r.useNamespace(ctx, moot, ns)
	case !moot.Spec.AdoptNamespace:
		r.namespaceUnavailable(moot, reasonNamespaceExists, fmt.Sprintf(
			"Namespace %q already exists and this Moot did not create it. Nothing is taken: pick another name or "+
				"namespacePattern, or set spec.adoptNamespace to true to have the Moot own it (it is then deleted with the Moot).", ns.Name))
		return false, nil
	}
	return r.adoptNamespace(ctx, moot, ns)
}

// adoptNamespace takes an existing namespace the Moot was explicitly told to adopt: it carries both
// ownership labels from now on and is deleted with the Moot.
func (r *MootReconciler) adoptNamespace(ctx context.Context, moot *kubemootv1alpha1.Moot, ns *corev1.Namespace) (bool, error) {
	markMootNamespace(ns, moot.Name)
	if err := r.Update(ctx, ns); err != nil {
		return false, err
	}
	logf.FromContext(ctx).Info("Adopted the Moot's namespace", "moot", moot.Name, "namespace", ns.Name)
	r.namespaceOwned(moot, ns.Name, kubemootv1alpha1.MootNamespaceAdopted)
	return true, nil
}

// useNamespace is what a default Moot does with the namespace its crews are in: it labels it with the
// Moot's name (kubemoot.ai/moot) so lookups and the other Moots find the owner, and never with
// app.kubernetes.io/managed-by=kubemoot, so the deletion gate (both labels) never fires for it. The
// namespace was not created by the operator and was not adopted on purpose: deleting the default Moot
// leaves it alone.
func (r *MootReconciler) useNamespace(ctx context.Context, moot *kubemootv1alpha1.Moot, ns *corev1.Namespace) (bool, error) {
	if ns.Labels == nil {
		ns.Labels = map[string]string{}
	}
	ns.Labels[kubemootv1alpha1.MootNamespaceLabel] = moot.Name
	if err := r.Update(ctx, ns); err != nil {
		return false, err
	}
	logf.FromContext(ctx).Info("The default Moot uses its namespace and will not delete it", "moot", moot.Name, "namespace", ns.Name)
	r.namespaceOwned(moot, ns.Name, kubemootv1alpha1.MootNamespaceUsed)
	return true, nil
}

// deleteNamespace deletes the Moot's namespace when, and only when, the Moot owns it: both labels name
// this Moot, the Moot recorded an origin, and the namespace is not one the operator must never delete.
// A namespace the Moot did not create or adopt is left alone, whatever the Moot's status says.
func (r *MootReconciler) deleteNamespace(ctx context.Context, moot *kubemootv1alpha1.Moot) error {
	name := moot.Status.Namespace
	if name == "" || moot.Status.NamespaceOrigin == "" || moot.Status.NamespaceOrigin == kubemootv1alpha1.MootNamespaceUsed {
		return nil // a namespace a Moot only uses is never deleted with it
	}
	ns := &corev1.Namespace{}
	if err := r.Get(ctx, types.NamespacedName{Name: name}, ns); err != nil {
		return client.IgnoreNotFound(err)
	}
	if !ownsNamespaceLabels(ns, moot.Name) || isProtectedNamespace(name) || !ns.DeletionTimestamp.IsZero() {
		return nil
	}
	logf.FromContext(ctx).Info("Deleting the Moot's namespace", "moot", moot.Name, "namespace", name)
	return client.IgnoreNotFound(r.Delete(ctx, ns))
}

// mootOf returns the Moot that owns a namespace, nil when none does yet: the Crew reconciler makes the
// default one when a Crew appears. A Moot being deleted is still the Moot, serving its crews until the
// last one has gone. An error means the read failed, which the caller retries and never treats as "no
// Moot". Moots are few and cluster scoped, so the lookup reads them from the cache and matches
// status.namespace.
func mootOf(ctx context.Context, c client.Reader, namespace string) (*kubemootv1alpha1.Moot, error) {
	if namespace == "" {
		return nil, nil // a Moot with no namespace yet owns none: "" matches nothing
	}
	moots := &kubemootv1alpha1.MootList{}
	if err := c.List(ctx, moots); err != nil {
		return nil, err
	}
	for i := range moots.Items {
		if moots.Items[i].Status.Namespace == namespace {
			return &moots.Items[i], nil
		}
	}
	return nil, nil
}

// mootRequestOf maps an object in a namespace to the Moot that owns the namespace; a namespace no
// Moot owns maps to nothing.
func mootRequestOf(ctx context.Context, c client.Reader, namespace string) []reconcile.Request {
	moot, err := mootOf(ctx, c, namespace)
	if err != nil || moot == nil {
		return nil
	}
	return []reconcile.Request{{NamespacedName: client.ObjectKeyFromObject(moot)}}
}

// enqueueMootOfNamespaceObject reconciles the Moot of an object's namespace.
func enqueueMootOfNamespaceObject(c client.Reader) handler.EventHandler {
	return handler.EnqueueRequestsFromMapFunc(func(ctx context.Context, obj client.Object) []reconcile.Request {
		return mootRequestOf(ctx, c, obj.GetNamespace())
	})
}

// enqueueMootsOfNamespace reconciles every Moot that has or would have the namespace: the owner, and a
// Moot waiting on it (refused, or finding it terminating), so a namespace being deleted or created wakes
// the Moot that is waiting.
func (r *MootReconciler) enqueueMootsOfNamespace(c client.Reader) handler.EventHandler {
	return handler.EnqueueRequestsFromMapFunc(func(ctx context.Context, obj client.Object) []reconcile.Request {
		moots := &kubemootv1alpha1.MootList{}
		if err := c.List(ctx, moots); err != nil {
			return nil
		}
		var reqs []reconcile.Request
		for i := range moots.Items {
			m := &moots.Items[i]
			want, err := r.namespaceName(m)
			if err == nil && want == obj.GetName() || obj.GetLabels()[kubemootv1alpha1.MootNamespaceLabel] == m.Name {
				reqs = append(reqs, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(m)})
			}
		}
		return reqs
	})
}
