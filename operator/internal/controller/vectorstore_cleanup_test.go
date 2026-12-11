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

package controller

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

func ragIn(ns, name string, deleting bool) *kubemootv1alpha1.RAGSource {
	rs := &kubemootv1alpha1.RAGSource{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns}}
	if deleting {
		now := metav1.NewTime(time.Now())
		rs.DeletionTimestamp = &now
		rs.Finalizers = []string{ragSourceFinalizer}
	}
	return rs
}

func storeSecretExists(t *testing.T, c client.Client) bool {
	t.Helper()
	err := c.Get(context.Background(), types.NamespacedName{Namespace: vsTestNS, Name: vectorStoreSecretName}, &corev1.Secret{})
	if err != nil && !apierrors.IsNotFound(err) {
		t.Fatal(err)
	}
	return err == nil
}

func cleanupClient(t *testing.T, objs ...client.Object) client.Client {
	t.Helper()
	return fake.NewClientBuilder().WithScheme(rbacTestClient(t).Scheme()).WithObjects(objs...).Build()
}

func TestTheSecretGoesOnlyWhenNoLiveRAGSourceIsLeftInTheNamespace(t *testing.T) {
	cases := map[string]struct {
		sources []client.Object
		gone    bool
	}{
		"another RAGSource lives":          {[]client.Object{ragIn(vsTestNS, "a", true), ragIn(vsTestNS, "b", false)}, false},
		"the rest are being deleted":       {[]client.Object{ragIn(vsTestNS, "a", true), ragIn(vsTestNS, "b", true)}, true},
		"none is left":                     {nil, true},
		"a RAGSource of another namespace": {[]client.Object{ragIn("other", "a", false)}, true},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			objs := append([]client.Object{&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: vectorStoreSecretName, Namespace: vsTestNS}}}, c.sources...)
			cl := cleanupClient(t, objs...)
			if _, err := releaseVectorStore(context.Background(), cl, vsTestNS); err != nil {
				t.Fatal(err)
			}
			if storeSecretExists(t, cl) == c.gone {
				t.Errorf("Secret present = %v, want gone = %v", !c.gone, c.gone)
			}
		})
	}
}

func TestReleasingAnAlreadyGoneSecretIsNotAnError(t *testing.T) {
	if _, err := releaseVectorStore(context.Background(), cleanupClient(t), vsTestNS); err != nil {
		t.Errorf("got %v, want nil", err)
	}
}

// The last RAGSource of a namespace may go only when the Secret is gone, and the Secret goes when the
// cleanup has dropped the schema and removed its finalizer: an uninstall that waits for the RAGSources then
// waits for that cleanup, while the operator is still there to do it.
func TestTheLastRAGSourceWaitsForTheSecretsFinalizer(t *testing.T) {
	held := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: vectorStoreSecretName, Namespace: vsTestNS,
		Labels: map[string]string{labelComponent: componentVectorStore}, Finalizers: []string{vectorStoreFinalizer}}}
	r, _, cl := cleanupReconciler(t, vsTestEndpnt, held, ragIn(vsTestNS, "a", true))
	released, err := releaseVectorStore(context.Background(), cl, vsTestNS)
	if err != nil || released {
		t.Fatalf("with the finalizer still on the Secret: released = %v, err = %v; want false, nil", released, err)
	}
	if !storeSecretExists(t, cl) {
		t.Fatal("the Secret is gone before its finalizer ran")
	}
	// the cleanup reconciler drops the schema and removes the finalizer
	if _, err := reconcileStoreSecret(r); err != nil {
		t.Fatal(err)
	}
	released, err = releaseVectorStore(context.Background(), cl, vsTestNS)
	if err != nil || !released {
		t.Errorf("after the cleanup: released = %v, err = %v; want true, nil", released, err)
	}
	// another live RAGSource: nothing to wait for
	other := cleanupClient(t, ragIn(vsTestNS, "a", true), ragIn(vsTestNS, "b", false))
	if released, err := releaseVectorStore(context.Background(), other, vsTestNS); err != nil || !released {
		t.Errorf("with another RAGSource alive: released = %v, err = %v; want true, nil", released, err)
	}
}

// An EmbeddingModel keeps its fingerprint in the namespace's schema: a live one keeps the Secret, and the last one going
// waits for the Secret like the last RAGSource does.
func TestAnEmbeddingModelIsAUserOfTheStore(t *testing.T) {
	held := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: vectorStoreSecretName, Namespace: vsTestNS,
		Labels: map[string]string{labelComponent: componentVectorStore}, Finalizers: []string{vectorStoreFinalizer}}}
	live := &kubemootv1alpha1.EmbeddingModel{ObjectMeta: metav1.ObjectMeta{Name: "e", Namespace: vsTestNS}}
	withModel := cleanupClient(t, held.DeepCopy(), live)
	if released, err := releaseVectorStore(context.Background(), withModel, vsTestNS); err != nil || !released || !storeSecretExists(t, withModel) {
		t.Errorf("with a live EmbeddingModel: released = %v, err = %v, secret kept = %v; want true, nil, true", released, err, storeSecretExists(t, withModel))
	}
	now := metav1.NewTime(time.Now())
	going := &kubemootv1alpha1.EmbeddingModel{ObjectMeta: metav1.ObjectMeta{Name: "e", Namespace: vsTestNS, DeletionTimestamp: &now, Finalizers: []string{embeddingModelFinalizer}}}
	last := cleanupClient(t, held.DeepCopy(), going)
	if released, err := releaseVectorStore(context.Background(), last, vsTestNS); err != nil || released {
		t.Errorf("the last EmbeddingModel going, Secret held by its finalizer: released = %v, err = %v; want false, nil", released, err)
	}
}

func deletingStoreSecret() *corev1.Secret {
	now := metav1.NewTime(time.Now())
	return &corev1.Secret{ObjectMeta: metav1.ObjectMeta{
		Name: vectorStoreSecretName, Namespace: vsTestNS, DeletionTimestamp: &now, Finalizers: []string{vectorStoreFinalizer},
		Labels: map[string]string{labelComponent: componentVectorStore},
	}}
}

func cleanupReconciler(t *testing.T, endpoint string, objs ...client.Object) (*VectorStoreCleanupReconciler, *recordingAdmin, client.Client) {
	t.Helper()
	stores, admin, c := newStores(t, endpoint, append([]client.Object{vsAdminSecret()}, objs...)...)
	return &VectorStoreCleanupReconciler{Client: c, Stores: stores}, admin, c
}

func reconcileStoreSecret(r *VectorStoreCleanupReconciler) (ctrl.Result, error) {
	return r.Reconcile(context.Background(), ctrl.Request{NamespacedName: types.NamespacedName{Namespace: vsTestNS, Name: vectorStoreSecretName}})
}

func TestADeletedSecretDropsTheNamespaceSchemaAndRoleThenLetsGo(t *testing.T) {
	r, admin, c := cleanupReconciler(t, vsTestEndpnt, deletingStoreSecret())

	if _, err := reconcileStoreSecret(r); err != nil {
		t.Fatal(err)
	}

	if len(admin.dropped) != 1 || admin.dropped[0].Schema != vsSchemaA || admin.dropped[0].Role != vsSchemaA {
		t.Fatalf("dropped = %+v, want schema and role %s", admin.dropped, vsSchemaA)
	}
	if storeSecretExists(t, c) {
		t.Error("the Secret is still held after its schema was dropped")
	}
}

func TestTheNamespaceWaitsWhileTheDatabaseCannotBeReached(t *testing.T) {
	r, admin, c := cleanupReconciler(t, vsTestEndpnt, deletingStoreSecret())
	admin.dropErr = errors.New("connection refused")

	res, err := reconcileStoreSecret(r)

	if err != nil || res.RequeueAfter != retryAfterStoreCleanupFailure {
		t.Errorf("result %+v, %v; want a retry later", res, err)
	}
	if !storeSecretExists(t, c) {
		t.Error("the Secret was released although its schema is still there")
	}
}

func TestWithoutAStoreSettingTheSecretIsReleasedWithoutADrop(t *testing.T) {
	r, admin, c := cleanupReconciler(t, "", deletingStoreSecret())

	if _, err := reconcileStoreSecret(r); err != nil {
		t.Fatal(err)
	}
	if len(admin.dropped) != 0 || storeSecretExists(t, c) {
		t.Errorf("dropped %d, Secret present %v; want no drop and the Secret released", len(admin.dropped), storeSecretExists(t, c))
	}
}

func TestALiveSecretIsLeftAlone(t *testing.T) {
	live := deletingStoreSecret()
	live.DeletionTimestamp = nil
	r, admin, c := cleanupReconciler(t, vsTestEndpnt, live)

	if _, err := reconcileStoreSecret(r); err != nil {
		t.Fatal(err)
	}
	if len(admin.dropped) != 0 || !storeSecretExists(t, c) {
		t.Error("a Secret that is not being deleted was dropped or released")
	}
}

func TestANamespaceWhoseStoreIsBeingRemovedWaitsInsteadOfUsingIt(t *testing.T) {
	v, admin, _ := newStores(t, vsTestEndpnt, vsAdminSecret(), deletingStoreSecret())

	err := v.Ensure(context.Background(), vsTestNS)

	if err == nil || !strings.Contains(err.Error(), "being removed") || len(admin.tenants) != 0 {
		t.Errorf("got %v after %d provisionings, want a wait", err, len(admin.tenants))
	}
}

func TestANewSecretHoldsTheCleanupFinalizer(t *testing.T) {
	v, _, c := newStores(t, vsTestEndpnt, vsAdminSecret())
	if err := v.Ensure(context.Background(), vsTestNS); err != nil {
		t.Fatal(err)
	}
	if f := storeSecretOf(t, c, vsTestNS).Finalizers; len(f) != 1 || f[0] != vectorStoreFinalizer {
		t.Errorf("finalizers = %v, want %s", f, vectorStoreFinalizer)
	}
}

// A Secret event reaches the objects of its namespace only for the vector store Secret, and a failed list reaches none.
func TestStoreSecretRequestsMapOnlyTheStoreSecret(t *testing.T) {
	cl := cleanupClient(t, ragIn(vsTestNS, "a", false), ragIn(vsTestNS, "b", true), ragIn("other", "c", false))
	secret := func(name string) client.Object {
		return &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: vsTestNS}}
	}
	reqs := storeSecretRequests(context.Background(), cl, secret(vectorStoreSecretName), &kubemootv1alpha1.RAGSourceList{})
	if len(reqs) != 2 || reqs[0].Name != "a" || reqs[1].Name != "b" || reqs[0].Namespace != vsTestNS {
		t.Errorf("the store Secret maps to %v, want a and b of %s", reqs, vsTestNS)
	}
	if got := storeSecretRequests(context.Background(), cl, secret("some-other-secret"), &kubemootv1alpha1.RAGSourceList{}); len(got) != 0 {
		t.Errorf("another Secret maps to %v, want none", got)
	}
	failing := fake.NewClientBuilder().WithScheme(rbacTestClient(t).Scheme()).WithInterceptorFuncs(interceptor.Funcs{
		List: func(context.Context, client.WithWatch, client.ObjectList, ...client.ListOption) error {
			return errors.New("the API server is down")
		}}).Build()
	if got := storeSecretRequests(context.Background(), failing, secret(vectorStoreSecretName), &kubemootv1alpha1.RAGSourceList{}); len(got) != 0 {
		t.Errorf("a failed list maps to %v, want none", got)
	}
}

// The last RAGSource and the last EmbeddingModel each keep their finalizer, with no error, while the Secret is held by
// its finalizer, and drop it once the Secret is gone.
func TestDeletionWaitsForTheSecretThenDropsItsFinalizer(t *testing.T) {
	now := metav1.NewTime(time.Now())
	held := func() *corev1.Secret {
		return &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: vectorStoreSecretName, Namespace: vsTestNS,
			Labels: map[string]string{labelComponent: componentVectorStore}, Finalizers: []string{vectorStoreFinalizer}}}
	}
	rag := &kubemootv1alpha1.RAGSource{ObjectMeta: metav1.ObjectMeta{Name: "r", Namespace: vsTestNS, DeletionTimestamp: &now, Finalizers: []string{ragSourceFinalizer}}}
	em := &kubemootv1alpha1.EmbeddingModel{ObjectMeta: metav1.ObjectMeta{Name: "e", Namespace: vsTestNS, DeletionTimestamp: &now, Finalizers: []string{embeddingModelFinalizer}}}
	for name, tc := range map[string]struct {
		obj    client.Object
		delete func(c client.Client, o client.Object) (ctrl.Result, error)
	}{
		"RAGSource": {rag, func(c client.Client, o client.Object) (ctrl.Result, error) {
			return (&RAGSourceReconciler{Client: c, ConfigCache: &ConfigCache{}}).handleDeletion(context.Background(), o.(*kubemootv1alpha1.RAGSource))
		}},
		"EmbeddingModel": {em, func(c client.Client, o client.Object) (ctrl.Result, error) {
			return (&EmbeddingModelReconciler{Client: c}).handleDeletion(context.Background(), o.(*kubemootv1alpha1.EmbeddingModel))
		}},
	} {
		t.Run(name, func(t *testing.T) { deletionWaitsForTheSecret(t, tc.obj, tc.delete, held) })
	}
}

// deletionWaitsForTheSecret deletes one object while the store Secret is held, checks the finalizer stays, finishes
// the store cleanup, and checks the object then goes.
func deletionWaitsForTheSecret(t *testing.T, original client.Object, del func(client.Client, client.Object) (ctrl.Result, error), held func() *corev1.Secret) {
	t.Helper()
	obj := original.DeepCopyObject().(client.Object)
	cl := cleanupClient(t, held(), obj)
	if _, err := del(cl, obj); err != nil {
		t.Fatalf("while the Secret is held: %v", err)
	}
	kept := original.DeepCopyObject().(client.Object)
	if err := cl.Get(context.Background(), client.ObjectKeyFromObject(obj), kept); err != nil || len(kept.GetFinalizers()) == 0 {
		t.Fatalf("the finalizer went while the Secret was held: err = %v, finalizers = %v", err, kept.GetFinalizers())
	}
	// the cleanup finishes: the Secret's finalizer goes and the Secret with it
	r, _, _ := cleanupReconciler(t, vsTestEndpnt, held())
	r.Client = cl
	if _, err := reconcileStoreSecret(r); err != nil {
		t.Fatal(err)
	}
	if _, err := del(cl, kept); err != nil {
		t.Fatalf("after the Secret is gone: %v", err)
	}
	gone := original.DeepCopyObject().(client.Object)
	if err := cl.Get(context.Background(), client.ObjectKeyFromObject(obj), gone); !apierrors.IsNotFound(err) {
		t.Errorf("the object still exists after the Secret went: err = %v, finalizers = %v", err, gone.GetFinalizers())
	}
}
