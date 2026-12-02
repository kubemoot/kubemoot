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
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/tools/events"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/internal/busacct"
)

const (
	busAccessFinalizer = "kubemoot.ai/busaccess-finalizer"
	busAccessDefault   = 15 * time.Minute
	busAccessSecret    = "busaccess-"
)

// BusAccessReconciler issues and ends the break-glass credentials: a short-lived, audited user of one
// namespace's account, for a person troubleshooting. Creating a BusAccess is the permission to ask;
// the credential is a Secret in the operator's namespace, removed when the access ends. Every issue
// and every end is an Event on the BusAccess and a line in the operator's log, and the server's own
// connection events name each connection the credential makes.
type BusAccessReconciler struct {
	client.Client
	Bus               *busacct.Manager
	OperatorNamespace string
	Recorder          events.EventRecorder
	// Now is the clock; nil means time.Now.
	Now func() time.Time
}

// +kubebuilder:rbac:groups=kubemoot.ai,resources=busaccesses,verbs=get;list;watch;update;patch
// +kubebuilder:rbac:groups=kubemoot.ai,resources=busaccesses/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=kubemoot.ai,resources=busaccesses/finalizers,verbs=update
// +kubebuilder:rbac:groups="",resources=secrets,verbs=create

func (r *BusAccessReconciler) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

// Reconcile issues the credential of a new BusAccess and ends the credential of an expired or
// deleted one.
func (r *BusAccessReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	ba := &kubemootv1alpha1.BusAccess{}
	if err := r.Get(ctx, req.NamespacedName, ba); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if !ba.DeletionTimestamp.IsZero() {
		return ctrl.Result{}, r.finish(ctx, ba, "deleted", false)
	}
	if !controllerutil.ContainsFinalizer(ba, busAccessFinalizer) {
		if err := addFinalizer(ctx, r.Client, ba, busAccessFinalizer); err != nil {
			return ctrl.Result{}, client.IgnoreNotFound(err)
		}
	}
	switch ba.Status.Phase {
	case kubemootv1alpha1.BusAccessActive:
		return r.watchExpiry(ctx, ba)
	case kubemootv1alpha1.BusAccessExpired, kubemootv1alpha1.BusAccessFailed:
		return ctrl.Result{}, nil
	}
	return r.issue(ctx, ba)
}

func duration(ba *kubemootv1alpha1.BusAccess) time.Duration {
	if ba.Spec.Duration == nil || ba.Spec.Duration.Duration == 0 {
		return busAccessDefault
	}
	return ba.Spec.Duration.Duration
}

func (r *BusAccessReconciler) issue(ctx context.Context, ba *kubemootv1alpha1.BusAccess) (ctrl.Result, error) {
	log := logf.FromContext(ctx)
	creds, err := r.Bus.MintBreakGlass(ctx, ba.Spec.Namespace, ba.Name, duration(ba), ba.Spec.Write)
	if err != nil {
		return r.fail(ctx, ba, err)
	}
	secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: busAccessSecret + ba.Name, Namespace: r.OperatorNamespace,
		Labels: map[string]string{"app.kubernetes.io/managed-by": "kubemoot-operator", "kubemoot.ai/busaccess": ba.Name}},
		Type: corev1.SecretTypeOpaque, Data: map[string][]byte{busacct.CredsKey: creds.File}}
	if err = controllerutil.SetOwnerReference(ba, secret, r.Scheme()); err != nil {
		return r.fail(ctx, ba, err)
	}
	if err = r.Create(ctx, secret); apierrors.IsAlreadyExists(err) {
		// A retry after the status failed to save: the Secret must hold the credential whose key is recorded, so
		// it is overwritten and the earlier one, which nothing records, is never revoked later by mistake.
		err = r.overwriteCreds(ctx, secret)
	}
	if err != nil {
		return ctrl.Result{}, err
	}
	expires := metav1.NewTime(creds.Expires)
	ba.Status = kubemootv1alpha1.BusAccessStatus{Phase: kubemootv1alpha1.BusAccessActive, ExpiresAt: &expires,
		SecretName: secret.Name, SecretNamespace: secret.Namespace, UserKey: creds.Public,
		Message: "the credential works until " + creds.Expires.UTC().Format(time.RFC3339)}
	if err = r.Status().Update(ctx, ba); err != nil {
		return ctrl.Result{}, err
	}
	mode := "read only"
	if ba.Spec.Write {
		mode = "read and write"
	}
	log.Info("Issued a break-glass credential", "busAccess", ba.Name, "namespace", ba.Spec.Namespace,
		"mode", mode, "expires", creds.Expires.UTC().Format(time.RFC3339), "userKey", creds.Public, "reason", ba.Spec.Reason)
	r.event(ba, "Issued", fmt.Sprintf("%s credential for the NATS account of namespace %s until %s: %s", mode,
		ba.Spec.Namespace, creds.Expires.UTC().Format(time.RFC3339), ba.Spec.Reason))
	return ctrl.Result{RequeueAfter: time.Until(creds.Expires) + time.Second}, nil
}

// overwriteCreds puts the new credential into the Secret that an earlier attempt left.
func (r *BusAccessReconciler) overwriteCreds(ctx context.Context, want *corev1.Secret) error {
	var cur corev1.Secret
	if err := r.Get(ctx, client.ObjectKeyFromObject(want), &cur); err != nil {
		return err
	}
	cur.Data = want.Data
	return r.Update(ctx, &cur)
}

func (r *BusAccessReconciler) watchExpiry(ctx context.Context, ba *kubemootv1alpha1.BusAccess) (ctrl.Result, error) {
	if ba.Status.ExpiresAt != nil && r.now().Before(ba.Status.ExpiresAt.Time) {
		return ctrl.Result{RequeueAfter: time.Until(ba.Status.ExpiresAt.Time) + time.Second}, nil
	}
	return ctrl.Result{}, r.finish(ctx, ba, "expired", true)
}

// finish ends an access: the user is revoked in the account, so a copy of the credential made before
// its expiry stops working at once, and the Secret is removed.
func (r *BusAccessReconciler) finish(ctx context.Context, ba *kubemootv1alpha1.BusAccess, why string, keep bool) error {
	if !controllerutil.ContainsFinalizer(ba, busAccessFinalizer) && !keep {
		return nil
	}
	if ba.Status.UserKey != "" && ba.Status.Phase == kubemootv1alpha1.BusAccessActive {
		if err := r.Bus.Revoke(ctx, ba.Spec.Namespace, ba.Status.UserKey); err != nil {
			return fmt.Errorf("revoking the break-glass user: %w", err)
		}
	}
	err := r.Delete(ctx, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: busAccessSecret + ba.Name,
		Namespace: r.OperatorNamespace}})
	if client.IgnoreNotFound(err) != nil {
		return err
	}
	logf.FromContext(ctx).Info("Ended a break-glass credential", "busAccess", ba.Name,
		"namespace", ba.Spec.Namespace, "why", why)
	r.event(ba, "Ended", "the credential was revoked ("+why+")")
	if !ba.DeletionTimestamp.IsZero() {
		return client.IgnoreNotFound(removeFinalizer(ctx, r.Client, ba, busAccessFinalizer))
	}
	ba.Status.Phase, ba.Status.SecretName = kubemootv1alpha1.BusAccessExpired, ""
	ba.Status.Message = "the credential has ended"
	return r.Status().Update(ctx, ba)
}

func (r *BusAccessReconciler) fail(ctx context.Context, ba *kubemootv1alpha1.BusAccess,
	cause error) (ctrl.Result, error) {
	ba.Status.Phase, ba.Status.Message = kubemootv1alpha1.BusAccessFailed, cause.Error()
	logf.FromContext(ctx).Info("Could not issue a break-glass credential", "busAccess", ba.Name, "error", cause.Error())
	return ctrl.Result{}, r.Status().Update(ctx, ba)
}

func (r *BusAccessReconciler) event(ba *kubemootv1alpha1.BusAccess, reason, note string) {
	if r.Recorder != nil {
		r.Recorder.Eventf(ba, nil, corev1.EventTypeNormal, reason, "BreakGlass", "%s", note)
	}
}

// SetupWithManager wires the controller.
func (r *BusAccessReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).For(&kubemootv1alpha1.BusAccess{}).Named("busaccess").Complete(r)
}
