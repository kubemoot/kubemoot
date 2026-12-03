/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package controller

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// The Moot resource against a real API server: the name rule that makes it one per namespace,
// the defaults, and the status controller.
var _ = Describe("Moot", func() {
	newNamespace := func() string {
		ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{GenerateName: "moot-test-"}}
		Expect(k8sClient.Create(ctx, ns)).To(Succeed())
		return ns.Name
	}
	newMoot := func(ns, name string) *kubemootv1alpha1.Moot {
		return &kubemootv1alpha1.Moot{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns}}
	}
	newCrew := func(ns, name string) *kubemootv1alpha1.Crew {
		crew := &kubemootv1alpha1.Crew{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns}}
		Expect(k8sClient.Create(ctx, crew)).To(Succeed())
		return crew
	}
	reconcileMoot := func(ns string) {
		r := &MootReconciler{Client: k8sClient}
		_, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{
			Namespace: ns, Name: kubemootv1alpha1.MootName}})
		Expect(err).NotTo(HaveOccurred())
	}
	get := func(ns string) *kubemootv1alpha1.Moot {
		m := &kubemootv1alpha1.Moot{}
		Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: ns, Name: kubemootv1alpha1.MootName}, m)).To(Succeed())
		return m
	}

	Context("one per namespace", func() {
		It("accepts the Moot named moot and refuses a second, differently named", func() {
			ns := newNamespace()
			Expect(k8sClient.Create(ctx, newMoot(ns, kubemootv1alpha1.MootName))).To(Succeed())

			err := k8sClient.Create(ctx, newMoot(ns, "second"))
			Expect(err).To(HaveOccurred())
			Expect(apierrors.IsInvalid(err)).To(BeTrue(), "the API server refuses it: %v", err)
			Expect(err.Error()).To(ContainSubstring("a Moot is named moot"))
		})

		It("refuses a wrong name even when the namespace has no Moot", func() {
			err := k8sClient.Create(ctx, newMoot(newNamespace(), "not-moot"))
			Expect(apierrors.IsInvalid(err)).To(BeTrue(), "got %v", err)
		})

		It("refuses a second Moot of the same name by the API server's own uniqueness", func() {
			ns := newNamespace()
			Expect(k8sClient.Create(ctx, newMoot(ns, kubemootv1alpha1.MootName))).To(Succeed())
			Expect(apierrors.IsAlreadyExists(k8sClient.Create(ctx, newMoot(ns, kubemootv1alpha1.MootName)))).To(BeTrue())
		})

		It("allows one Moot in each namespace", func() {
			Expect(k8sClient.Create(ctx, newMoot(newNamespace(), kubemootv1alpha1.MootName))).To(Succeed())
			Expect(k8sClient.Create(ctx, newMoot(newNamespace(), kubemootv1alpha1.MootName))).To(Succeed())
		})
	})

	Context("defaults", func() {
		It("keeps the store on NATS and retains its data on delete when the spec is empty", func() {
			ns := newNamespace()
			m := newMoot(ns, kubemootv1alpha1.MootName)
			Expect(k8sClient.Create(ctx, m)).To(Succeed())
			Expect(m.Spec.Store).NotTo(BeNil())
			Expect(m.Spec.Store.Backend).To(Equal(kubemootv1alpha1.MootStoreBackendNATS))
			Expect(m.Spec.Store.RetainOnDelete).NotTo(BeNil())
			Expect(*m.Spec.Store.RetainOnDelete).To(BeTrue())
			Expect(m.Spec.Door).To(BeNil(), "reserved sections stay absent")
			Expect(m.Spec.Memory).To(BeNil())
			Expect(m.Spec.Bus).To(BeNil())
			Expect(m.Spec.Archetype).To(BeNil())
			Expect(m.Spec.Crews).To(BeNil())
		})

		It("defaults the store on a manifest that has no spec key at all", func() {
			ns := newNamespace()
			u := &unstructured.Unstructured{}
			u.SetGroupVersionKind(kubemootv1alpha1.GroupVersion.WithKind("Moot"))
			u.SetName(kubemootv1alpha1.MootName)
			u.SetNamespace(ns)
			Expect(k8sClient.Create(ctx, u)).To(Succeed())
			store, found, err := unstructured.NestedMap(u.Object, "spec", "store")
			Expect(err).NotTo(HaveOccurred())
			Expect(found).To(BeTrue())
			Expect(store).To(HaveKeyWithValue("backend", "nats"))
			Expect(store).To(HaveKeyWithValue("retainOnDelete", true))
		})

		It("keeps retainOnDelete false when the installer sets it", func() {
			m := newMoot(newNamespace(), kubemootv1alpha1.MootName)
			off := false
			m.Spec.Store = &kubemootv1alpha1.MootStore{RetainOnDelete: &off}
			Expect(k8sClient.Create(ctx, m)).To(Succeed())
			Expect(*m.Spec.Store.RetainOnDelete).To(BeFalse())
			Expect(m.Spec.Store.Backend).To(Equal(kubemootv1alpha1.MootStoreBackendNATS))
		})

		It("refuses a store backend that does not exist", func() {
			m := newMoot(newNamespace(), kubemootv1alpha1.MootName)
			m.Spec.Store = &kubemootv1alpha1.MootStore{Backend: "mysql"}
			Expect(k8sClient.Create(ctx, m)).NotTo(Succeed())
		})
	})

	Context("the door", func() {
		It("carries the Crew's access rules: trustedHops without askers is refused", func() {
			m := newMoot(newNamespace(), kubemootv1alpha1.MootName)
			m.Spec.Door = &kubemootv1alpha1.MootDoor{Access: &kubemootv1alpha1.DiscussionAccess{
				TrustedHops: []kubemootv1alpha1.TrustedHop{{Name: "front", PublicKeys: []string{"-----BEGIN PUBLIC KEY-----"}}},
			}}
			err := k8sClient.Create(ctx, m)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("trustedHops needs askers"))
		})
	})

	Context("status", func() {
		It("lists the crews, reports every section NotYetWired and records the generation", func() {
			ns := newNamespace()
			newCrew(ns, "member-two")
			newCrew(ns, "member-one")
			Expect(k8sClient.Create(ctx, newMoot(ns, kubemootv1alpha1.MootName))).To(Succeed())

			reconcileMoot(ns)
			m := get(ns)

			Expect(m.Status.ObservedGeneration).To(Equal(m.Generation))
			Expect(m.Status.Crews).To(Equal([]kubemootv1alpha1.MootCrewStatus{
				{Name: "member-one", Lifetime: kubemootv1alpha1.MootCrewLifetimeStanding},
				{Name: "member-two", Lifetime: kubemootv1alpha1.MootCrewLifetimeStanding},
			}))
			for _, t := range mootConditionTypes {
				c := meta.FindStatusCondition(m.Status.Conditions, t)
				Expect(c).NotTo(BeNil(), t)
				Expect(c.Status).To(Equal(metav1.ConditionUnknown), t)
				Expect(c.Reason).To(Equal("NotYetWired"), t)
				Expect(c.ObservedGeneration).To(Equal(m.Generation), t)
			}
		})

		It("follows the crews and the generation", func() {
			ns := newNamespace()
			Expect(k8sClient.Create(ctx, newMoot(ns, kubemootv1alpha1.MootName))).To(Succeed())
			reconcileMoot(ns)
			Expect(get(ns).Status.Crews).To(BeEmpty())

			newCrew(ns, "late")
			m := get(ns)
			off := false
			m.Spec.Store.RetainOnDelete = &off
			Expect(k8sClient.Update(ctx, m)).To(Succeed())
			reconcileMoot(ns)

			m = get(ns)
			Expect(m.Generation).To(BeNumerically(">", 1))
			Expect(m.Status.ObservedGeneration).To(Equal(m.Generation))
			Expect(m.Status.Crews).To(Equal([]kubemootv1alpha1.MootCrewStatus{{Name: "late", Lifetime: kubemootv1alpha1.MootCrewLifetimeStanding}}))

			Expect(k8sClient.Delete(ctx, &kubemootv1alpha1.Crew{ObjectMeta: metav1.ObjectMeta{Name: "late", Namespace: ns}})).To(Succeed())
		})

		It("touches nothing when a reconcile finds nothing changed", func() {
			ns := newNamespace()
			Expect(k8sClient.Create(ctx, newMoot(ns, kubemootv1alpha1.MootName))).To(Succeed())
			reconcileMoot(ns)
			before := get(ns).ResourceVersion
			reconcileMoot(ns)
			Expect(get(ns).ResourceVersion).To(Equal(before))
		})

		It("reconciles a namespace with no Moot to nothing", func() {
			reconcileMoot(newNamespace())
		})
	})

	Context("finalizer", func() {
		It("adds the finalizer, and holds the deletion while the namespace has crews", func() {
			ns := newNamespace()
			crew := newCrew(ns, "stays")
			Expect(k8sClient.Create(ctx, newMoot(ns, kubemootv1alpha1.MootName))).To(Succeed())

			reconcileMoot(ns)
			m := get(ns)
			Expect(controllerutil.ContainsFinalizer(m, mootFinalizer)).To(BeTrue())

			Expect(k8sClient.Delete(ctx, m)).To(Succeed())
			reconcileMoot(ns)
			held := get(ns)
			Expect(held.DeletionTimestamp).NotTo(BeNil(), "held while a crew remains")
			ready := meta.FindStatusCondition(held.Status.Conditions, kubemootv1alpha1.MootConditionReady)
			Expect(ready).NotTo(BeNil())
			Expect(ready.Reason).To(Equal(reasonDeletionHeld))

			Expect(k8sClient.Delete(ctx, crew)).To(Succeed())
			reconcileMoot(ns)
			err := k8sClient.Get(ctx, client.ObjectKeyFromObject(m), &kubemootv1alpha1.Moot{})
			Expect(apierrors.IsNotFound(err)).To(BeTrue(), "the Moot goes once the namespace has no crew: %v", err)
		})

		It("deletes at once when the namespace has no crew", func() {
			ns := newNamespace()
			Expect(k8sClient.Create(ctx, newMoot(ns, kubemootv1alpha1.MootName))).To(Succeed())
			reconcileMoot(ns)
			Expect(k8sClient.Delete(ctx, get(ns))).To(Succeed())
			reconcileMoot(ns)
			err := k8sClient.Get(ctx, types.NamespacedName{Namespace: ns, Name: kubemootv1alpha1.MootName}, &kubemootv1alpha1.Moot{})
			Expect(apierrors.IsNotFound(err)).To(BeTrue(), "the Moot is gone: %v", err)
		})
	})

	// The API server has no namespace controller in this environment, so this test does that
	// controller's step: it deletes the namespace, then the namespace's crews, then the Moot, and
	// checks that the Moot goes once its crews have: a namespace being deleted always converges.
	Context("namespace deletion", func() {
		It("converges: the Moot is held while its crews stay and goes when the last one has", func() {
			ns := newNamespace()
			crew := newCrew(ns, "member")
			Expect(k8sClient.Create(ctx, newMoot(ns, kubemootv1alpha1.MootName))).To(Succeed())
			reconcileMoot(ns)

			Expect(k8sClient.Delete(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns}})).To(Succeed())
			terminating := &corev1.Namespace{}
			Expect(k8sClient.Get(ctx, types.NamespacedName{Name: ns}, terminating)).To(Succeed())
			Expect(terminating.Status.Phase).To(Equal(corev1.NamespaceTerminating))

			m := get(ns)
			off := false
			m.Spec.Store.RetainOnDelete = &off
			Expect(k8sClient.Update(ctx, m)).To(Succeed(), "a Moot in a terminating namespace still updates")
			reconcileMoot(ns)
			m = get(ns)
			Expect(m.Status.ObservedGeneration).To(Equal(m.Generation), "status still patches while the namespace terminates")

			Expect(k8sClient.Delete(ctx, m)).To(Succeed(), "no admission rule refuses deleting a Moot")
			reconcileMoot(ns)
			Expect(get(ns).DeletionTimestamp).NotTo(BeNil(), "the Moot waits for the crew")

			Expect(k8sClient.Delete(ctx, crew)).To(Succeed())
			reconcileMoot(ns)
			err := k8sClient.Get(ctx, types.NamespacedName{Namespace: ns, Name: kubemootv1alpha1.MootName}, &kubemootv1alpha1.Moot{})
			Expect(apierrors.IsNotFound(err)).To(BeTrue(), "the Moot is gone: %v", err)
		})
	})
})
