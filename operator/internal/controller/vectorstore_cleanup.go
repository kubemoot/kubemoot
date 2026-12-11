/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

// vectorstore_cleanup.go removes a namespace's corner of the vector store when the
// namespace has no RAGSource left (a gateway's tool index is a RAGSource too). The last
// RAGSource to go deletes the namespace's Secret and waits until it is gone; the Secret's finalizer
// holds it until the schema and role are dropped, so the same cleanup runs when the whole namespace is
// deleted.
package controller

import (
	"context"
	"errors"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/internal/vectorstore"
)

// retryAfterStoreCleanupFailure is the safety net when the database cannot be reached to drop
// a namespace's schema; the namespace's deletion waits for it.
const retryAfterStoreCleanupFailure = 30 * time.Second

// releaseVectorStore deletes the namespace's vector store Secret when nothing in the namespace uses it any more.
// A RAGSource or an EmbeddingModel uses it, since an EmbeddingModel keeps its fingerprint there. One that is being
// deleted does not count.
//
// It reports whether the caller may drop its own finalizer. That is false while the Secret still exists, held by its
// finalizer until the schema and role are dropped. The caller then stays, so an uninstall that waits for it also waits
// for the cleanup, and the operator is still there to finish it. The Secret going raises an event that reconciles
// the waiting objects (storeSecretRequests), so nothing polls.
//
// Two objects deleted together both see the other as gone. The last to check deletes the Secret, and deleting it
// twice is not an error. While another user lives, the Secret is not this one's to wait for, so it reports true.
func releaseVectorStore(ctx context.Context, c client.Client, namespace string) (bool, error) {
	if live, err := storeHasLiveUser(ctx, c, namespace); err != nil || live {
		return true, err
	}
	secret := &corev1.Secret{}
	secret.Name, secret.Namespace = vectorStoreSecretName, namespace
	if err := client.IgnoreNotFound(c.Delete(ctx, secret)); err != nil {
		return false, err
	}
	err := c.Get(ctx, client.ObjectKeyFromObject(secret), secret)
	return apierrors.IsNotFound(err), client.IgnoreNotFound(err)
}

// storeHasLiveUser reports whether a RAGSource or an EmbeddingModel of the namespace, which keeps its fingerprint in
// the namespace's schema, is not being deleted: while one lives the schema stays.
func storeHasLiveUser(ctx context.Context, c client.Client, namespace string) (bool, error) {
	var sources kubemootv1alpha1.RAGSourceList
	if err := c.List(ctx, &sources, client.InNamespace(namespace)); err != nil {
		return false, err
	}
	for i := range sources.Items {
		if sources.Items[i].DeletionTimestamp.IsZero() {
			return true, nil
		}
	}
	var models kubemootv1alpha1.EmbeddingModelList
	if err := c.List(ctx, &models, client.InNamespace(namespace)); err != nil {
		return false, err
	}
	for i := range models.Items {
		if models.Items[i].DeletionTimestamp.IsZero() {
			return true, nil
		}
	}
	return false, nil
}

// storeSecretRequests maps an event of the namespace's vector store Secret to reconcile requests for every object of
// the listed kind in the Secret's namespace. Any other object maps to nothing, and so does a failed list: the next
// event or reconcile of those objects reads the Secret again.
func storeSecretRequests(ctx context.Context, c client.Reader, obj client.Object, list client.ObjectList) []reconcile.Request {
	if obj.GetName() != vectorStoreSecretName {
		return nil
	}
	if err := c.List(ctx, list, client.InNamespace(obj.GetNamespace())); err != nil {
		return nil
	}
	items, err := meta.ExtractList(list)
	if err != nil {
		return nil
	}
	reqs := make([]reconcile.Request, 0, len(items))
	for _, item := range items {
		if o, ok := item.(client.Object); ok {
			reqs = append(reqs, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(o)})
		}
	}
	return reqs
}

// isStoreSecretName passes only the namespace's vector store Secret, for the watches that wait on it.
func isStoreSecretName() predicate.Predicate {
	return predicate.NewPredicateFuncs(func(o client.Object) bool { return o.GetName() == vectorStoreSecretName })
}

// Drop removes a namespace's schema and role from the store.
func (v *VectorStores) Drop(ctx context.Context, namespace string) error {
	settings := v.Config.GetVectorStore()
	if settings == nil {
		return errVectorStoreNotConfigured
	}
	ep, err := vectorstore.ParseEndpoint(settings.Endpoint)
	if err != nil {
		return err
	}
	login, err := v.adminLogin(ctx, ep, settings)
	if err != nil {
		return err
	}
	name := vectorStoreSchema(namespace)
	return v.Admin.Drop(ctx, login, vectorstore.Tenant{Schema: name, Role: name})
}

// VectorStoreCleanupReconciler drops the schema and role of a namespace whose vector store
// Secret is being deleted, then lets the Secret go.
type VectorStoreCleanupReconciler struct {
	client.Client
	Stores *VectorStores
}

// +kubebuilder:rbac:groups=core,resources=secrets,verbs=get;list;watch;create;update;patch;delete

// Reconcile drops the namespace's schema and role once its Secret is being deleted.
func (r *VectorStoreCleanupReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	secret := &corev1.Secret{}
	if err := r.Get(ctx, req.NamespacedName, secret); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if secret.DeletionTimestamp.IsZero() || !controllerutil.ContainsFinalizer(secret, vectorStoreFinalizer) {
		return ctrl.Result{}, nil
	}
	log := logf.FromContext(ctx)
	switch err := r.Stores.Drop(ctx, secret.Namespace); {
	case errors.Is(err, errVectorStoreNotConfigured):
		// The installation no longer has a store to clean; nothing to reach, nothing to keep.
		log.Info("The vector store is no longer configured; releasing the namespace's Secret without dropping a schema", "namespace", secret.Namespace)
	case err != nil:
		log.Error(err, "Dropping the namespace's vector store failed; trying again", "namespace", secret.Namespace)
		return ctrl.Result{RequeueAfter: retryAfterStoreCleanupFailure}, nil
	default:
		log.Info("Dropped the namespace's vector store schema and role", "namespace", secret.Namespace)
	}
	if err := removeFinalizer(ctx, r.Client, secret, vectorStoreFinalizer); err != nil {
		return ctrl.Result{}, fmt.Errorf("release the vector store Secret: %w", err)
	}
	return ctrl.Result{}, nil
}

// SetupWithManager watches the namespaces' vector store Secrets.
func (r *VectorStoreCleanupReconciler) SetupWithManager(mgr ctrl.Manager) error {
	isStoreSecret := predicate.NewPredicateFuncs(func(o client.Object) bool {
		return o.GetName() == vectorStoreSecretName && o.GetLabels()[labelComponent] == componentVectorStore
	})
	return ctrl.NewControllerManagedBy(mgr).
		For(&corev1.Secret{}, builder.WithPredicates(isStoreSecret)).
		Named("vectorstore-cleanup").
		Complete(r)
}
