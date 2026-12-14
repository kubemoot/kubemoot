package controller

import (
	"context"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/events"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	aiv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// The Moot owns every crew in its namespace, standing ones too. The cluster's garbage collector deletes the
// crews when the Moot goes (envtest runs no garbage collector, so the test does what it does: deletes the
// owned crew), and each crew's finalizer still promotes its facts before it is released.
var _ = Describe("A Moot owns its crews", func() {
	ctx := context.Background()

	// scene makes a namespace with a standing crew reconciled twice (finalizer, then owner references).
	scene := func(ns string) (*CrewReconciler, *fakeRetirement, types.NamespacedName) {
		const name = "standing"
		Expect(k8sClient.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns}})).To(Succeed())
		Expect(k8sClient.Create(ctx, &aiv1alpha1.Crew{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns},
			Spec: aiv1alpha1.CrewSpec{Description: "standing"}})).To(Succeed())
		store := &fakeRetirement{namespace: ns}
		r := &CrewReconciler{Client: k8sClient, Scheme: k8sClient.Scheme(), ConfigCache: NewConfigCache(),
			MemoryStore: fixedStore[CrewRetirement](store), Recorder: events.NewFakeRecorder(16)}
		key := types.NamespacedName{Name: name, Namespace: ns}
		for range 2 {
			_, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: key})
			Expect(err).NotTo(HaveOccurred())
		}
		crew := &aiv1alpha1.Crew{}
		Expect(k8sClient.Get(ctx, key, crew)).To(Succeed())
		Expect(crew.Finalizers).NotTo(BeEmpty())
		Expect(crew.OwnerReferences).To(HaveLen(1))
		Expect(crew.OwnerReferences[0].Kind).To(Equal("Moot"))
		Expect(crew.OwnerReferences[0].Name).To(Equal(ns))
		// The Moot controller is not running: say which namespace the operator's default Moot serves.
		moot := &aiv1alpha1.Moot{}
		Expect(k8sClient.Get(ctx, types.NamespacedName{Name: ns}, moot)).To(Succeed())
		moot.Status.Namespace = ns
		Expect(k8sClient.Status().Update(ctx, moot)).To(Succeed())
		return r, store, key
	}
	// deleteAsCollector does what the garbage collector does for an owned object: deletes it. envtest runs
	// no garbage collector, so the owner reference is asserted and the deletion is made here.
	deleteAsCollector := func(r *CrewReconciler, key types.NamespacedName) {
		crew := &aiv1alpha1.Crew{}
		Expect(k8sClient.Get(ctx, key, crew)).To(Succeed())
		Expect(k8sClient.Delete(ctx, crew)).To(Succeed())
		_, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: key})
		Expect(err).NotTo(HaveOccurred())
	}
	gone := func(key types.NamespacedName) bool {
		return errors.IsNotFound(k8sClient.Get(ctx, key, &aiv1alpha1.Crew{}))
	}

	It("names the Moot as owner, and a crew deleted while its Moot is live promotes its facts first", func() {
		const ns = "moot-owner-live"
		r, store, key := scene(ns)
		labels := map[string]string{"app": MootStoreName}
		dep := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: MootStoreName, Namespace: ns},
			Spec: appsv1.DeploymentSpec{Selector: &metav1.LabelSelector{MatchLabels: labels},
				Template: corev1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: labels},
					Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "store", Image: "store:test"}}}}}}
		Expect(k8sClient.Create(ctx, dep)).To(Succeed())
		dep.Status.Replicas, dep.Status.ReadyReplicas, dep.Status.AvailableReplicas = 1, 1, 1
		Expect(k8sClient.Status().Update(ctx, dep)).To(Succeed())
		deleteAsCollector(r, key)
		Expect(store.calls).To(ContainElement("promote " + key.Name))
		Expect(gone(key)).To(BeTrue())
	})

	It("lets the finalizer release a crew the collector deletes with its Moot, which skips the promotion by design", func() {
		const ns = "moot-owner-gone"
		r, store, key := scene(ns)
		Expect(k8sClient.Delete(ctx, &aiv1alpha1.Moot{ObjectMeta: metav1.ObjectMeta{Name: ns}})).To(Succeed())
		deleteAsCollector(r, key)
		Expect(store.calls).To(BeEmpty(), "the store goes with the Moot: its facts have nowhere to live")
		Expect(gone(key)).To(BeTrue(), "the finalizer still runs and releases the crew")
	})
})
