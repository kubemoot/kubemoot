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
	"encoding/json"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	aiv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

const (
	everyCrewFirst  = "owner-moot"
	everyCrewSecond = "second"
)

var _ = Describe("Crew Controller", func() {
	const (
		crewName  = "test-crew"
		namespace = testDefaultNS
	)

	ctx := context.Background()

	newReconciler := func() *CrewReconciler {
		return &CrewReconciler{
			Client:      k8sClient,
			Scheme:      k8sClient.Scheme(),
			ConfigCache: NewConfigCache(),
		}
	}

	namespacedName := types.NamespacedName{
		Name:      crewName,
		Namespace: namespace,
	}

	Context("Finalizer management", func() {
		It("should add the crew finalizer on first reconciliation", func() {
			crew := &aiv1alpha1.Crew{
				ObjectMeta: metav1.ObjectMeta{
					Name:      crewName,
					Namespace: namespace,
				},
				Spec: aiv1alpha1.CrewSpec{
					Description: "test crew for finalizer",
				},
			}
			Expect(k8sClient.Create(ctx, crew)).To(Succeed())

			reconciler := newReconciler()
			result, err := reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: namespacedName})
			Expect(err).NotTo(HaveOccurred())
			Expect(isFinalizerRequeue(result)).To(BeTrue(), "should requeue immediately after adding finalizer")

			// Verify finalizer was added
			updated := &aiv1alpha1.Crew{}
			Expect(k8sClient.Get(ctx, namespacedName, updated)).To(Succeed())
			Expect(controllerutil.ContainsFinalizer(updated, crewFinalizer)).To(BeTrue())

			// Cleanup
			updated.Finalizers = nil
			Expect(k8sClient.Update(ctx, updated)).To(Succeed())
			Expect(k8sClient.Delete(ctx, updated)).To(Succeed())
		})
	})

	Context("Every crew has a Moot", func() {
		It("makes the namespace's Moot with secure defaults, and the crew's agents their own ServiceAccount", func() {
			const ns = "every-crew-moot"
			Expect(k8sClient.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns}})).To(Succeed())
			crew := &aiv1alpha1.Crew{ObjectMeta: metav1.ObjectMeta{Name: everyCrewFirst, Namespace: ns}, Spec: aiv1alpha1.CrewSpec{Description: "a crew"}}
			Expect(k8sClient.Create(ctx, crew)).To(Succeed())
			reconciler := newReconciler()
			key := types.NamespacedName{Name: everyCrewFirst, Namespace: ns}
			for i := 0; i < 2; i++ {
				_, err := reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: key})
				Expect(err).NotTo(HaveOccurred())
			}

			moot := &aiv1alpha1.Moot{}
			Expect(k8sClient.Get(ctx, types.NamespacedName{Name: ns}, moot)).To(Succeed())
			Expect(moot.Labels).To(HaveKeyWithValue(labelMadeBy, madeByOperatorValue))
			Expect(moot.Spec.AdoptNamespace).To(BeFalse(), "a default Moot uses its namespace; it does not adopt it")
			Expect(*moot.Spec.Door.Access.AllowAnonymous).To(BeFalse())
			Expect(moot.Spec.Memory.PersonScope.Enabled).To(BeFalse())
			Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: ns, Name: everyCrewFirst + "-agents"}, &corev1.ServiceAccount{})).To(Succeed())

			got := &aiv1alpha1.Crew{}
			Expect(k8sClient.Get(ctx, key, got)).To(Succeed())
			Expect(got.Status.DiscussionEndpoint).To(ContainSubstring(mootDoorGatewayName))

			// A second crew lands in the same Moot, and the Moot is not made again.
			second := &aiv1alpha1.Crew{ObjectMeta: metav1.ObjectMeta{Name: everyCrewSecond, Namespace: ns}, Spec: aiv1alpha1.CrewSpec{Description: "the other"}}
			Expect(k8sClient.Create(ctx, second)).To(Succeed())
			for i := 0; i < 2; i++ {
				_, err := reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: everyCrewSecond, Namespace: ns}})
				Expect(err).NotTo(HaveOccurred())
			}
			again := &aiv1alpha1.Moot{}
			Expect(k8sClient.Get(ctx, types.NamespacedName{Name: ns}, again)).To(Succeed())
			Expect(again.UID).To(Equal(moot.UID))

			for _, name := range []string{everyCrewFirst, everyCrewSecond} {
				c := &aiv1alpha1.Crew{}
				Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: ns, Name: name}, c)).To(Succeed())
				c.Finalizers = nil
				Expect(k8sClient.Update(ctx, c)).To(Succeed())
				Expect(k8sClient.Delete(ctx, c)).To(Succeed())
			}
		})
	})

	Context("Deletion handling", func() {
		// A namespace's lifecycle belongs to its Moot alone: a crew's deletion never deletes the namespace,
		// whatever annotation the crew carries or label the namespace has (the old manage-namespace
		// annotation and the managed-namespace label no longer mean anything).
		It("never deletes the crew's namespace, whatever the old consent markers say", func() {
			const crewName = "crew-keeps-ns"
			nsName := "crew-keeps-ns-test"
			Expect(k8sClient.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{
				Name: nsName,
				Labels: map[string]string{
					labelCrew: crewName, testLabelManagedBy: "kubemoot-operator", "kubemoot.ai/managed-namespace": valueTrue,
				},
			}})).To(Succeed())
			crew := &aiv1alpha1.Crew{
				ObjectMeta: metav1.ObjectMeta{
					Name: crewName, Namespace: nsName,
					Annotations: map[string]string{"kubemoot.ai/manage-namespace": valueTrue},
				},
				Spec: aiv1alpha1.CrewSpec{Description: "a crew that asks for its namespace to go"},
			}
			Expect(k8sClient.Create(ctx, crew)).To(Succeed())

			reconciler := newReconciler()
			key := types.NamespacedName{Name: crewName, Namespace: nsName}
			_, err := reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: key})
			Expect(err).NotTo(HaveOccurred())
			updated := &aiv1alpha1.Crew{}
			Expect(k8sClient.Get(ctx, key, updated)).To(Succeed())
			Expect(k8sClient.Delete(ctx, updated)).To(Succeed())
			_, err = reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: key})
			Expect(err).NotTo(HaveOccurred())

			got := &corev1.Namespace{}
			Expect(k8sClient.Get(ctx, types.NamespacedName{Name: nsName}, got)).To(Succeed())
			Expect(got.DeletionTimestamp.IsZero()).To(BeTrue(), "only a Moot deletes a namespace")
		})

		It("should NOT label a protected namespace", func() {
			crew := &aiv1alpha1.Crew{
				ObjectMeta: metav1.ObjectMeta{Name: "crew-in-kube-system", Namespace: testKubeSystemNS},
			}
			Expect(newReconciler().reconcileNamespaceLabel(ctx, crew)).To(Succeed())
			got := &corev1.Namespace{}
			Expect(k8sClient.Get(ctx, types.NamespacedName{Name: testKubeSystemNS}, got)).To(Succeed())
			Expect(got.Labels).NotTo(HaveKey(labelCrew))
		})
	})

	Context("Revision record", func() {
		It("records a status revision, mirrors it on the namespace, and removes it on deletion", func() {
			const nsName = "crew-revisions-ns"
			const revCrew = "crew-rev-test"
			Expect(k8sClient.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: nsName}})).To(Succeed())

			crew := &aiv1alpha1.Crew{
				ObjectMeta: metav1.ObjectMeta{
					Name:        revCrew,
					Namespace:   nsName,
					Annotations: crewForgeAnnotations(),
					Labels:      map[string]string{crewVersionLabel: revTestVersion},
				},
				Spec: aiv1alpha1.CrewSpec{Description: "crew for revision record test"},
			}
			Expect(k8sClient.Create(ctx, crew)).To(Succeed())

			key := types.NamespacedName{Name: revCrew, Namespace: nsName}
			reconciler := newReconciler()
			for range 2 {
				_, err := reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: key})
				Expect(err).NotTo(HaveOccurred())
			}

			updated := &aiv1alpha1.Crew{}
			Expect(k8sClient.Get(ctx, key, updated)).To(Succeed())
			Expect(updated.Status.Revisions).To(HaveLen(1))
			rev := updated.Status.Revisions[0]
			Expect(rev.Revision).To(Equal(revTestHash))
			Expect(rev.Source).To(Equal(revTestSource))
			Expect(rev.Owner).To(Equal(revTestOwner))
			Expect(rev.Channel).To(Equal(testBundle))
			Expect(rev.CrewVersion).To(Equal(revTestVersion))
			Expect(rev.DeployedAt).To(Equal(revTestDeployedAt))
			Expect(rev.ObservedAt.IsZero()).To(BeFalse())

			ns := &corev1.Namespace{}
			Expect(k8sClient.Get(ctx, types.NamespacedName{Name: nsName}, ns)).To(Succeed())
			var crews map[string]map[string]string
			Expect(json.Unmarshal([]byte(ns.Annotations[annoNamespaceCrews]), &crews)).To(Succeed())
			Expect(crews).To(HaveKeyWithValue(revCrew, map[string]string{
				"source": revTestSource, "owner": revTestOwner, "revision": revTestHash,
				"channel": testBundle, "crewVersion": revTestVersion, "deployedAt": revTestDeployedAt,
			}))

			// A redeploy with a new revision prepends a second entry.
			updated.Annotations[annoCrewForgeRevision] = "b1c2d3e-dirty"
			Expect(k8sClient.Update(ctx, updated)).To(Succeed())
			_, err := reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: key})
			Expect(err).NotTo(HaveOccurred())
			Expect(k8sClient.Get(ctx, key, updated)).To(Succeed())
			Expect(updated.Status.Revisions).To(HaveLen(2))
			Expect(updated.Status.Revisions[0].Revision).To(Equal("b1c2d3e-dirty"))

			Expect(k8sClient.Delete(ctx, updated)).To(Succeed())
			_, err = reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: key})
			Expect(err).NotTo(HaveOccurred())
			Expect(errors.IsNotFound(k8sClient.Get(ctx, key, &aiv1alpha1.Crew{}))).To(BeTrue())

			ns = &corev1.Namespace{}
			Expect(k8sClient.Get(ctx, types.NamespacedName{Name: nsName}, ns)).To(Succeed())
			Expect(ns.Annotations).NotTo(HaveKey(annoNamespaceCrews))
		})
	})
})
