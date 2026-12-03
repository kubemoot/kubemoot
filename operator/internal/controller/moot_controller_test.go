/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package controller

import (
	"errors"
	"fmt"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// The Moot resource against a real API server: it is cluster scoped and named for the project, its
// namespace pattern is checked and immutable, the defaults, the status controller, and the namespace
// it creates, refuses, adopts and deletes.
var _ = Describe("Moot", func() {
	var counter int
	newNamespace := func() string {
		ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{GenerateName: "moot-test-"}}
		Expect(k8sClient.Create(ctx, ns)).To(Succeed())
		return ns.Name
	}
	uniqueName := func() string {
		counter++
		return fmt.Sprintf("proj%d-%d", GinkgoParallelProcess(), counter)
	}
	// newMoot is a Moot of the given name that has no namespace yet: the controller creates it.
	newMoot := func(name string) *kubemootv1alpha1.Moot {
		return &kubemootv1alpha1.Moot{ObjectMeta: metav1.ObjectMeta{Name: name}}
	}
	// adopting is a Moot named for an existing namespace, which it adopts.
	adopting := func(ns string) *kubemootv1alpha1.Moot { return adoptingMoot(ns, kubemootv1alpha1.MootSpec{}) }
	newCrew := func(ns, name string) *kubemootv1alpha1.Crew {
		crew := &kubemootv1alpha1.Crew{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns}}
		Expect(k8sClient.Create(ctx, crew)).To(Succeed())
		return crew
	}
	reconcileMoot := func(name string) {
		GinkgoHelper()
		r := &MootReconciler{Client: k8sClient}
		_, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: name}})
		Expect(err).NotTo(HaveOccurred())
	}
	get := func(name string) *kubemootv1alpha1.Moot {
		GinkgoHelper()
		m := &kubemootv1alpha1.Moot{}
		Expect(k8sClient.Get(ctx, types.NamespacedName{Name: name}, m)).To(Succeed())
		return m
	}
	getNamespace := func(name string) *corev1.Namespace {
		GinkgoHelper()
		ns := &corev1.Namespace{}
		Expect(k8sClient.Get(ctx, types.NamespacedName{Name: name}, ns)).To(Succeed())
		return ns
	}

	Context("cluster scoped and named for the project", func() {
		It("takes any name, and two Moots may share neither a name nor an owned namespace", func() {
			name := uniqueName()
			Expect(k8sClient.Create(ctx, newMoot(name))).To(Succeed())
			Expect(apierrors.IsAlreadyExists(k8sClient.Create(ctx, newMoot(name)))).To(BeTrue())
			Expect(k8sClient.Create(ctx, newMoot(uniqueName()))).To(Succeed())
		})

		It("is not namespaced", func() {
			m := newMoot(uniqueName())
			m.Namespace = testDefaultNS
			err := k8sClient.Create(ctx, m)
			if err == nil {
				Expect(get(m.Name).Namespace).To(BeEmpty())
			}
		})
	})

	Context("the Moot's name", func() {
		It("is a DNS-1123 label: a valid name is accepted", func() {
			for _, name := range []string{"a", selCrew, "my-project-2", "a1", strings.Repeat("a", 63)} {
				m := newMoot(name)
				err := k8sClient.Create(ctx, m)
				if apierrors.IsAlreadyExists(err) {
					continue // a name of an earlier run of this suite
				}
				Expect(err).NotTo(HaveOccurred(), name)
			}
		})

		It("is refused when it is not one: capitals, dots, underscores, a leading or trailing hyphen, 64 characters", func() {
			for _, name := range []string{"Pilot", "my.project", "my_project", "-pilot", "pilot-", strings.Repeat("a", 64)} {
				err := k8sClient.Create(ctx, newMoot(name))
				Expect(apierrors.IsInvalid(err)).To(BeTrue(), "%q: %v", name, err)
				Expect(err.Error()).To(ContainSubstring("DNS-1123 label"), name)
			}
		})
	})

	Context("the namespace the pattern resolves to", func() {
		It("must also be a label of at most 63 characters", func() {
			long := newMoot(strings.Repeat("a", 60))
			long.Spec.NamespacePattern = mootTestPattern
			err := k8sClient.Create(ctx, long)
			Expect(apierrors.IsInvalid(err)).To(BeTrue(), "%v", err)
			Expect(err.Error()).To(ContainSubstring("must be a valid namespace name"))

			fits := newMoot(strings.Repeat("b", 58))
			fits.Spec.NamespacePattern = mootTestPattern
			Expect(k8sClient.Create(ctx, fits)).To(Succeed(), "5 + 58 = 63")
		})

		It("must start and end with a letter or digit", func() {
			for _, pattern := range []string{"-*", "*-", "-*-"} {
				m := newMoot(uniqueName())
				m.Spec.NamespacePattern = pattern
				err := k8sClient.Create(ctx, m)
				Expect(apierrors.IsInvalid(err)).To(BeTrue(), "%q: %v", pattern, err)
			}
		})
	})

	Context("spec.namespacePattern", func() {
		It("accepts exactly one star among lowercase letters, digits and hyphens", func() {
			for _, pattern := range []string{"*", mootTestPattern, "jon-*-moot", "*-x"} {
				m := newMoot(uniqueName())
				m.Spec.NamespacePattern = pattern
				Expect(k8sClient.Create(ctx, m)).To(Succeed(), pattern)
			}
		})

		It("refuses no star, two stars, capitals and other characters", func() {
			for _, pattern := range []string{"no-star", "a-*-*", "Moot-*", "moot_*", "moot.*", "moot/*"} {
				m := newMoot(uniqueName())
				m.Spec.NamespacePattern = pattern
				err := k8sClient.Create(ctx, m)
				Expect(apierrors.IsInvalid(err)).To(BeTrue(), "%q: %v", pattern, err)
			}
		})

		It("cannot change once the Moot exists, and cannot be added later", func() {
			m := newMoot(uniqueName())
			m.Spec.NamespacePattern = mootTestPattern
			Expect(k8sClient.Create(ctx, m)).To(Succeed())

			m.Spec.NamespacePattern = "other-*"
			err := k8sClient.Update(ctx, m)
			Expect(apierrors.IsInvalid(err)).To(BeTrue(), "%v", err)
			Expect(err.Error()).To(ContainSubstring("namespacePattern is immutable"))

			m = get(m.Name)
			m.Spec.NamespacePattern = ""
			Expect(apierrors.IsInvalid(k8sClient.Update(ctx, m))).To(BeTrue(), "removing it moves the namespace too")

			bare := newMoot(uniqueName())
			Expect(k8sClient.Create(ctx, bare)).To(Succeed())
			bare.Spec.NamespacePattern = "late-*"
			Expect(apierrors.IsInvalid(k8sClient.Update(ctx, bare))).To(BeTrue(), "adding one moves the namespace")
		})

		It("leaves the rest of the spec editable", func() {
			m := newMoot(uniqueName())
			m.Spec.NamespacePattern = mootTestPattern
			Expect(k8sClient.Create(ctx, m)).To(Succeed())
			m.Spec.AdoptNamespace = true
			Expect(k8sClient.Update(ctx, m)).To(Succeed())
		})
	})

	Context("defaults", func() {
		It("keeps the store on NATS when the spec is empty", func() {
			m := newMoot(uniqueName())
			Expect(k8sClient.Create(ctx, m)).To(Succeed())
			Expect(m.Spec.Store).NotTo(BeNil())
			Expect(m.Spec.Store.Backend).To(Equal(kubemootv1alpha1.MootStoreBackendNATS))
			Expect(m.Spec.NamespacePattern).To(BeEmpty(), "the install default applies, in KubemootConfig")
			Expect(m.Spec.Door).To(BeNil(), "reserved sections stay absent")
			Expect(m.Spec.Memory).To(BeNil())
			Expect(m.Spec.Bus).To(BeNil())
			Expect(m.Spec.Archetype).To(BeNil())
			Expect(m.Spec.Crews).To(BeNil())
		})

		It("defaults the store on a manifest that has no spec key at all, and has no retainOnDelete", func() {
			u := &unstructured.Unstructured{}
			u.SetGroupVersionKind(kubemootv1alpha1.GroupVersion.WithKind("Moot"))
			u.SetName(uniqueName())
			Expect(k8sClient.Create(ctx, u)).To(Succeed())
			store, found, err := unstructured.NestedMap(u.Object, "spec", "store")
			Expect(err).NotTo(HaveOccurred())
			Expect(found).To(BeTrue())
			Expect(store).To(HaveKeyWithValue("backend", "nats"))
			Expect(store).NotTo(HaveKey("retainOnDelete"))
		})

		It("refuses a store backend that does not exist", func() {
			m := newMoot(uniqueName())
			m.Spec.Store = &kubemootv1alpha1.MootStore{Backend: "mysql"}
			Expect(k8sClient.Create(ctx, m)).NotTo(Succeed())
		})
	})

	Context("the door", func() {
		It("carries the Crew's access rules: trustedHops without askers is refused", func() {
			m := newMoot(uniqueName())
			m.Spec.Door = &kubemootv1alpha1.MootDoor{Access: &kubemootv1alpha1.DiscussionAccess{
				TrustedHops: []kubemootv1alpha1.TrustedHop{{Name: "front", PublicKeys: []string{"-----BEGIN PUBLIC KEY-----"}}},
			}}
			err := k8sClient.Create(ctx, m)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("trustedHops needs askers"))
		})
	})

	Context("the namespace", func() {
		It("creates it from the pattern with both ownership labels and records it", func() {
			m := newMoot(uniqueName())
			m.Spec.NamespacePattern = mootTestPattern
			Expect(k8sClient.Create(ctx, m)).To(Succeed())
			reconcileMoot(m.Name)

			got := get(m.Name)
			Expect(got.Status.Namespace).To(Equal("moot-" + m.Name))
			Expect(got.Status.NamespaceOrigin).To(Equal(kubemootv1alpha1.MootNamespaceCreated))
			ns := getNamespace(got.Status.Namespace)
			Expect(ns.Labels).To(HaveKeyWithValue("app.kubernetes.io/managed-by", mootNamespaceManagedBy))
			Expect(ns.Labels).To(HaveKeyWithValue(kubemootv1alpha1.MootNamespaceLabel, m.Name))
			cond := meta.FindStatusCondition(got.Status.Conditions, kubemootv1alpha1.MootConditionNamespaceAvailable)
			Expect(cond).NotTo(BeNil())
			Expect(cond.Status).To(Equal(metav1.ConditionTrue))
		})

		It("refuses a namespace that exists and takes nothing, reporting why", func() {
			ns := newNamespace()
			Expect(k8sClient.Create(ctx, newMoot(ns))).To(Succeed())
			reconcileMoot(ns)

			got := get(ns)
			Expect(got.Status.Namespace).To(BeEmpty())
			cond := meta.FindStatusCondition(got.Status.Conditions, kubemootv1alpha1.MootConditionNamespaceAvailable)
			Expect(cond).NotTo(BeNil())
			Expect(cond.Status).To(Equal(metav1.ConditionFalse))
			Expect(cond.Reason).To(Equal(reasonNamespaceExists))
			Expect(getNamespace(ns).Labels).NotTo(HaveKey(kubemootv1alpha1.MootNamespaceLabel))
		})

		It("takes the namespace once the Moot opts in to adopting it", func() {
			ns := newNamespace()
			m := newMoot(ns)
			Expect(k8sClient.Create(ctx, m)).To(Succeed())
			reconcileMoot(ns)
			Expect(get(ns).Status.Namespace).To(BeEmpty())

			m = get(ns)
			m.Spec.AdoptNamespace = true
			Expect(k8sClient.Update(ctx, m)).To(Succeed())
			reconcileMoot(ns)

			got := get(ns)
			Expect(got.Status.Namespace).To(Equal(ns))
			Expect(got.Status.NamespaceOrigin).To(Equal(kubemootv1alpha1.MootNamespaceAdopted))
			Expect(getNamespace(ns).Labels).To(HaveKeyWithValue(kubemootv1alpha1.MootNamespaceLabel, ns))
		})

		It("does not take a namespace another Moot owns, even with adoptNamespace", func() {
			ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{GenerateName: "moot-test-", Labels: map[string]string{
				"app.kubernetes.io/managed-by": mootNamespaceManagedBy, kubemootv1alpha1.MootNamespaceLabel: "owner-moot"}}}
			Expect(k8sClient.Create(ctx, ns)).To(Succeed())
			Expect(k8sClient.Create(ctx, adopting(ns.Name))).To(Succeed())
			reconcileMoot(ns.Name)

			got := get(ns.Name)
			Expect(got.Status.Namespace).To(BeEmpty())
			cond := meta.FindStatusCondition(got.Status.Conditions, kubemootv1alpha1.MootConditionNamespaceAvailable)
			Expect(cond).NotTo(BeNil())
			Expect(cond.Reason).To(Equal(reasonNamespaceOwned))
			Expect(getNamespace(ns.Name).Labels).To(HaveKeyWithValue(kubemootv1alpha1.MootNamespaceLabel, "owner-moot"))
		})
	})

	Context("status", func() {
		It("lists the crews, reports every section NotYetWired and records the generation", func() {
			ns := newNamespace()
			newCrew(ns, "member-two")
			newCrew(ns, "member-one")
			Expect(k8sClient.Create(ctx, adopting(ns))).To(Succeed())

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
			Expect(k8sClient.Create(ctx, adopting(ns))).To(Succeed())
			reconcileMoot(ns)
			Expect(get(ns).Status.Crews).To(BeEmpty())

			newCrew(ns, "late")
			m := get(ns)
			m.Spec.Store.Backend = kubemootv1alpha1.MootStoreBackendNATS
			m.Spec.Memory = &kubemootv1alpha1.MootMemory{}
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
			Expect(k8sClient.Create(ctx, adopting(ns))).To(Succeed())
			reconcileMoot(ns)
			before := get(ns).ResourceVersion
			reconcileMoot(ns)
			Expect(get(ns).ResourceVersion).To(Equal(before))
		})

		It("reconciles a Moot that does not exist to nothing", func() {
			reconcileMoot(uniqueName())
		})
	})

	// The API server has no namespace controller in this environment, so a deleted namespace stays
	// Terminating: these tests check the deletion request, never the namespace's disappearance.
	Context("spec.namespaceMetadata", func() {
		namespaceOf := func(m *kubemootv1alpha1.Moot) *corev1.Namespace {
			GinkgoHelper()
			reconcileMoot(m.Name)
			return getNamespace(get(m.Name).Status.Namespace)
		}
		It("is applied to the namespace the Moot creates, with the Pod Security default", func() {
			m := newMoot(uniqueName())
			m.Spec.NamespaceMetadata = &kubemootv1alpha1.MootNamespaceMetadata{
				Labels:      map[string]string{mootTestTeamKey: rjAlpha},
				Annotations: map[string]string{"kubemoot.ai/replicate-secrets": "image-pull"},
			}
			Expect(k8sClient.Create(ctx, m)).To(Succeed())
			ns := namespaceOf(m)
			Expect(ns.Labels).To(HaveKeyWithValue(mootTestTeamKey, rjAlpha))
			Expect(ns.Labels).To(HaveKeyWithValue("pod-security.kubernetes.io/enforce", "baseline"))
			Expect(ns.Annotations).To(HaveKeyWithValue("kubemoot.ai/replicate-secrets", "image-pull"))
			Expect(ns.Labels).To(HaveKeyWithValue(kubemootv1alpha1.MootNamespaceLabel, m.Name), "the ownership labels stay")
			applied := get(m.Name).Status.AppliedNamespaceMetadata
			Expect(applied.Labels).To(ConsistOf("pod-security.kubernetes.io/enforce", mootTestTeamKey))
			Expect(applied.Annotations).To(ConsistOf("kubemoot.ai/replicate-secrets"))
		})

		It("keeps the namespace in sync on a change, and removes a key only because the operator applied it", func() {
			m := newMoot(uniqueName())
			m.Spec.NamespaceMetadata = &kubemootv1alpha1.MootNamespaceMetadata{Labels: map[string]string{mootTestTeamKey: rjAlpha, "env": "qa"}}
			Expect(k8sClient.Create(ctx, m)).To(Succeed())
			ns := namespaceOf(m)
			ns.Labels["added-by-hand"] = mootTestByHand
			Expect(k8sClient.Update(ctx, ns)).To(Succeed())

			m = get(m.Name)
			m.Spec.NamespaceMetadata = &kubemootv1alpha1.MootNamespaceMetadata{Labels: map[string]string{mootTestTeamKey: "beta"}}
			Expect(k8sClient.Update(ctx, m)).To(Succeed())
			ns = namespaceOf(m)
			Expect(ns.Labels).To(HaveKeyWithValue(mootTestTeamKey, "beta"), "an update is applied")
			Expect(ns.Labels).NotTo(HaveKey("env"), "a key the operator applied and the spec dropped is removed")
			Expect(ns.Labels).To(HaveKeyWithValue("added-by-hand", mootTestByHand), "a key the operator did not set is never stripped")
		})

		It("sets the Pod Security level the Moot names instead of the default", func() {
			m := newMoot(uniqueName())
			m.Spec.NamespaceMetadata = &kubemootv1alpha1.MootNamespaceMetadata{Labels: map[string]string{"pod-security.kubernetes.io/enforce": mootTestRestricted}}
			Expect(k8sClient.Create(ctx, m)).To(Succeed())
			Expect(namespaceOf(m).Labels).To(HaveKeyWithValue("pod-security.kubernetes.io/enforce", mootTestRestricted))
		})

		It("refuses the two ownership labels", func() {
			for _, key := range []string{"app.kubernetes.io/managed-by", kubemootv1alpha1.MootNamespaceLabel} {
				m := newMoot(uniqueName())
				m.Spec.NamespaceMetadata = &kubemootv1alpha1.MootNamespaceMetadata{Labels: map[string]string{key: "x"}}
				err := k8sClient.Create(ctx, m)
				Expect(apierrors.IsInvalid(err)).To(BeTrue(), "%s: %v", key, err)
				Expect(err.Error()).To(ContainSubstring("ownership labels"))
			}
		})

		It("is not applied by a default Moot, which sets its kubemoot.ai/moot label and nothing else", func() {
			ns := newNamespace()
			def := defaultMoot(ns)
			def.Spec.NamespaceMetadata = &kubemootv1alpha1.MootNamespaceMetadata{Labels: map[string]string{mootTestTeamKey: rjAlpha}}
			Expect(k8sClient.Create(ctx, def)).To(Succeed())
			reconcileMoot(ns)
			labels := getNamespace(ns).Labels
			Expect(labels).To(HaveKeyWithValue(kubemootv1alpha1.MootNamespaceLabel, ns))
			Expect(labels).NotTo(HaveKey(mootTestTeamKey))
			Expect(labels).NotTo(HaveKey("pod-security.kubernetes.io/enforce"))
			Expect(get(ns).Status.AppliedNamespaceMetadata).To(BeNil())
		})
	})

	Context("deletion", func() {
		It("deletes the crews, then the namespace it created, then goes", func() {
			m := newMoot(uniqueName())
			Expect(k8sClient.Create(ctx, m)).To(Succeed())
			reconcileMoot(m.Name)
			ns := get(m.Name).Status.Namespace
			crew := newCrew(ns, "member")
			crew.Finalizers = []string{"test.example/retire"}
			Expect(k8sClient.Update(ctx, crew)).To(Succeed())

			Expect(k8sClient.Delete(ctx, get(m.Name))).To(Succeed(), "no admission rule refuses deleting a Moot")
			reconcileMoot(m.Name)
			gone := &kubemootv1alpha1.Crew{}
			Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(crew), gone)).To(Succeed())
			Expect(gone.DeletionTimestamp).NotTo(BeNil(), "the crews are deleted first")
			Expect(getNamespace(ns).DeletionTimestamp).To(BeNil(), "the namespace waits for the crews")
			ready := meta.FindStatusCondition(get(m.Name).Status.Conditions, kubemootv1alpha1.MootConditionReady)
			Expect(ready).NotTo(BeNil())
			Expect(ready.Reason).To(Equal(reasonDeletingCrews))

			gone.Finalizers = nil
			Expect(k8sClient.Update(ctx, gone)).To(Succeed())
			reconcileMoot(m.Name)
			Expect(getNamespace(ns).DeletionTimestamp).NotTo(BeNil(), "the namespace it created is deleted")
			err := k8sClient.Get(ctx, types.NamespacedName{Name: m.Name}, &kubemootv1alpha1.Moot{})
			Expect(apierrors.IsNotFound(err)).To(BeTrue(), "the Moot is gone: %v", err)
		})

		It("deletes a namespace it adopted", func() {
			ns := newNamespace()
			Expect(k8sClient.Create(ctx, adopting(ns))).To(Succeed())
			reconcileMoot(ns)
			Expect(k8sClient.Delete(ctx, get(ns))).To(Succeed())
			reconcileMoot(ns)
			Expect(getNamespace(ns).DeletionTimestamp).NotTo(BeNil())
		})

		It("keeps a namespace whose labels do not both name the Moot, and still goes", func() {
			ns := newNamespace()
			Expect(k8sClient.Create(ctx, adopting(ns))).To(Succeed())
			reconcileMoot(ns)
			n := getNamespace(ns)
			n.Labels["app.kubernetes.io/managed-by"] = mootTestElse
			Expect(k8sClient.Update(ctx, n)).To(Succeed())

			Expect(k8sClient.Delete(ctx, get(ns))).To(Succeed())
			reconcileMoot(ns)
			Expect(getNamespace(ns).DeletionTimestamp).To(BeNil(), "not owned by both labels: kept")
			err := k8sClient.Get(ctx, types.NamespacedName{Name: ns}, &kubemootv1alpha1.Moot{})
			Expect(apierrors.IsNotFound(err)).To(BeTrue(), "%v", err)
		})

		// A default Moot (made by the operator for a namespace with crews) uses the namespace and never deletes it.
		It("keeps the namespace a default Moot uses, labelled for the Moot only, when the Moot is deleted", func() {
			ns := newNamespace()
			def := defaultMoot(ns)
			Expect(k8sClient.Create(ctx, def)).To(Succeed())
			reconcileMoot(ns)

			got := get(ns)
			Expect(got.Status.NamespaceOrigin).To(Equal(kubemootv1alpha1.MootNamespaceUsed))
			labels := getNamespace(ns).Labels
			Expect(labels).To(HaveKeyWithValue(kubemootv1alpha1.MootNamespaceLabel, ns))
			Expect(labels).NotTo(HaveKey("app.kubernetes.io/managed-by"), "the deletion gate needs both labels")

			Expect(k8sClient.Delete(ctx, got)).To(Succeed())
			reconcileMoot(ns)
			Expect(getNamespace(ns).DeletionTimestamp).To(BeNil(), "a default Moot never deletes the namespace it uses")
			err := k8sClient.Get(ctx, types.NamespacedName{Name: ns}, &kubemootv1alpha1.Moot{})
			Expect(apierrors.IsNotFound(err)).To(BeTrue(), "%v", err)
		})

		It("keeps the namespace of a Moot that never got one", func() {
			ns := newNamespace()
			Expect(k8sClient.Create(ctx, newMoot(ns))).To(Succeed()) // refused: not adopting
			reconcileMoot(ns)
			Expect(k8sClient.Delete(ctx, get(ns))).To(Succeed())
			reconcileMoot(ns)
			Expect(getNamespace(ns).DeletionTimestamp).To(BeNil())
			err := k8sClient.Get(ctx, types.NamespacedName{Name: ns}, &kubemootv1alpha1.Moot{})
			Expect(apierrors.IsNotFound(err)).To(BeTrue(), "%v", err)
		})

		It("holds the Moot, namespace and all, while the data cannot be deleted", func() {
			ns := newNamespace()
			Expect(k8sClient.Create(ctx, adopting(ns))).To(Succeed())
			r := &MootReconciler{Client: k8sClient, Data: &recordingRemover{err: errors.New("the bus is down")}}
			_, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: ns}})
			Expect(err).NotTo(HaveOccurred())
			Expect(k8sClient.Delete(ctx, get(ns))).To(Succeed())
			_, err = r.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: ns}})
			Expect(err).To(HaveOccurred())
			Expect(getNamespace(ns).DeletionTimestamp).To(BeNil())
			Expect(get(ns).DeletionTimestamp).NotTo(BeNil())
		})
	})
})
