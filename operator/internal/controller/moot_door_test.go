/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package controller

import (
	"fmt"
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"k8s.io/apimachinery/pkg/api/meta"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

const (
	specKey            = "spec"
	kubemootAPIVersion = "kubemoot.ai/v1alpha1"
	groupStaff         = "staff"
)

var _ = Describe("The Moot's door", func() {
	var ns string

	newNamespace := func() string {
		n := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{GenerateName: "door-"}}
		Expect(k8sClient.Create(ctx, n)).To(Succeed())
		return n.Name
	}
	crewIn := func(namespace, name string) *kubemootv1alpha1.Crew {
		c := &kubemootv1alpha1.Crew{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
			Spec:       kubemootv1alpha1.CrewSpec{Discussion: &kubemootv1alpha1.DiscussionConfig{}},
		}
		Expect(k8sClient.Create(ctx, c)).To(Succeed())
		return c
	}
	mootIn := func(namespace string, door *kubemootv1alpha1.MootDoor) *kubemootv1alpha1.Moot {
		m := &kubemootv1alpha1.Moot{
			ObjectMeta: metav1.ObjectMeta{Name: kubemootv1alpha1.MootName, Namespace: namespace},
			Spec:       kubemootv1alpha1.MootSpec{Door: door},
		}
		Expect(k8sClient.Create(ctx, m)).To(Succeed())
		return m
	}
	mootReconciler := func() *MootReconciler {
		return &MootReconciler{Client: k8sClient, Scheme: k8sClient.Scheme(), ConfigCache: NewConfigCache()}
	}
	reconcileMootDoor := func(namespace string) {
		GinkgoHelper()
		_, err := mootReconciler().Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{
			Namespace: namespace, Name: kubemootv1alpha1.MootName}})
		Expect(err).NotTo(HaveOccurred())
	}
	deployments := func(namespace string) []string {
		list := &appsv1.DeploymentList{}
		Expect(k8sClient.List(ctx, list, client.InNamespace(namespace))).To(Succeed())
		names := make([]string, 0, len(list.Items))
		for _, d := range list.Items {
			names = append(names, d.Name)
		}
		return names
	}
	reconcileCrew := func(c *kubemootv1alpha1.Crew, moot *kubemootv1alpha1.Moot) {
		GinkgoHelper()
		r := &CrewReconciler{Client: k8sClient, Scheme: k8sClient.Scheme(), ConfigCache: NewConfigCache()}
		_, _, _ = r.reconcileDiscussion(ctx, c, moot)
	}

	BeforeEach(func() { ns = newNamespace() })

	It("runs one gateway for the Moot, whatever the number of crews", func() {
		crewIn(ns, "alpha")
		crewIn(ns, "beta")
		moot := mootIn(ns, &kubemootv1alpha1.MootDoor{})
		reconcileMootDoor(ns)

		Expect(deployments(ns)).To(ConsistOf(mootDoorGatewayName))
		d := &appsv1.Deployment{}
		Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: ns, Name: mootDoorGatewayName}, d)).To(Succeed())
		Expect(metav1.IsControlledBy(d, moot)).To(BeTrue(), "the door goes with the Moot")
		Expect(envText(d.Spec.Template.Spec.Containers[0].Env, "ACCESS_CREW")).To(Equal(""), "no oidc, no verifier: nothing to bind")

		got := &kubemootv1alpha1.Moot{}
		Expect(k8sClient.Get(ctx, mootKey(ns), got)).To(Succeed())
		Expect(got.Status.DoorAddress).To(Equal(fmt.Sprintf("http://%s.%s.svc.cluster.local", mootDoorGatewayName, ns)))
		auth := meta.FindStatusCondition(got.Status.Conditions, kubemootv1alpha1.MootConditionAuthentication)
		Expect(auth).NotTo(BeNil())
		Expect(auth.Reason).To(Equal(reasonRequired), "identity is required by default")
	})

	It("reports the door's Authentication condition on the Moot, not on a crew", func() {
		crew := crewIn(ns, "alpha")
		mootIn(ns, &kubemootv1alpha1.MootDoor{Access: &kubemootv1alpha1.DiscussionAccess{AllowAnonymous: ptr.To(true)}})
		reconcileMootDoor(ns)
		got := &kubemootv1alpha1.Moot{}
		Expect(k8sClient.Get(ctx, mootKey(ns), got)).To(Succeed())
		Expect(meta.FindStatusCondition(got.Status.Conditions, kubemootv1alpha1.MootConditionAuthentication).Reason).To(Equal(reasonAnonymous))
		Expect(meta.FindStatusCondition(crew.Status.Conditions, "Authentication")).To(BeNil())
	})

	It("keeps a crew's own door when the namespace has no Moot", func() {
		crew := crewIn(ns, "alone")
		reconcileCrew(crew, nil)
		Expect(deployments(ns)).To(ConsistOf("alone-discussion"))
		Expect(crew.Status.DiscussionEndpoint).To(Equal(fmt.Sprintf("http://alone-discussion.%s.svc.cluster.local", ns)))
		var cond *metav1.Condition
		reconcileMootCondition(crew, nil)
		cond = meta.FindStatusCondition(crew.Status.Conditions, conditionTypeMoot)
		Expect(cond.Reason).To(Equal(reasonMootDefaulted))
	})

	It("takes a crew's own door away when a Moot appears, and gives it back when the Moot goes", func() {
		crew := crewIn(ns, "alone")
		reconcileCrew(crew, nil)
		Expect(deployments(ns)).To(ConsistOf("alone-discussion"))

		moot := mootIn(ns, &kubemootv1alpha1.MootDoor{})
		reconcileCrew(crew, moot)
		reconcileMootDoor(ns)
		Expect(deployments(ns)).To(ConsistOf(mootDoorGatewayName), "the crew's own gateway is gone, the Moot's serves it")
		Expect(crew.Status.DiscussionEndpoint).To(Equal(fmt.Sprintf("http://%s.%s.svc.cluster.local", mootDoorGatewayName, ns)))

		current := &kubemootv1alpha1.Moot{}
		Expect(k8sClient.Get(ctx, mootKey(ns), current)).To(Succeed())
		controllerRemoveFinalizers(current)
		Expect(k8sClient.Delete(ctx, current)).To(Succeed())
		Eventually(func() bool {
			m, err := mootOf(ctx, k8sClient, ns)
			return err == nil && m == nil
		}).Should(BeTrue())
		reconcileCrew(crew, nil)
		Expect(deployments(ns)).To(ContainElement("alone-discussion"), "without a Moot the crew runs its own door again")
	})

	It("does not touch an object of the crew's name that the crew does not control", func() {
		crew := crewIn(ns, "alone")
		other := &appsv1.Deployment{
			ObjectMeta: metav1.ObjectMeta{Name: "alone-discussion", Namespace: ns},
			Spec: appsv1.DeploymentSpec{
				Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"a": "b"}},
				Template: corev1.PodTemplateSpec{
					ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"a": "b"}},
					Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: "c", Image: "i"}}},
				},
			},
		}
		Expect(k8sClient.Create(ctx, other)).To(Succeed())
		moot := mootIn(ns, &kubemootv1alpha1.MootDoor{})
		reconcileCrew(crew, moot)
		Expect(deployments(ns)).To(ContainElement("alone-discussion"))
	})

	It("answers a crew that is not enabled with no endpoint", func() {
		crew := crewIn(ns, "off")
		crew.Spec.Discussion = &kubemootv1alpha1.DiscussionConfig{Enabled: ptr.To(false)}
		moot := mootIn(ns, &kubemootv1alpha1.MootDoor{})
		reconcileCrew(crew, moot)
		Expect(crew.Status.DiscussionEndpoint).To(BeEmpty())
	})

	It("is wired so that a Moot with no door settings still gets the default rule", func() {
		mootIn(ns, nil)
		reconcileMootDoor(ns)
		got := &kubemootv1alpha1.Moot{}
		Expect(k8sClient.Get(ctx, mootKey(ns), got)).To(Succeed())
		Expect(meta.FindStatusCondition(got.Status.Conditions, kubemootv1alpha1.MootConditionAuthentication).Reason).To(Equal(reasonRequired))
	})
})

var _ = Describe("The Crew fields that moved to the Moot", func() {
	crew := func(mutate func(spec map[string]interface{})) error {
		spec := map[string]interface{}{}
		mutate(spec)
		u := &unstructured.Unstructured{Object: map[string]interface{}{
			"apiVersion": kubemootAPIVersion, "kind": "Crew",
			"metadata": map[string]interface{}{"generateName": "moved-", "namespace": credNamespace},
			specKey:    spec,
		}}
		err := k8sClient.Create(ctx, u)
		if err == nil {
			DeferCleanup(func() { _ = k8sClient.Delete(ctx, u) })
		}
		return err
	}
	refused := func(err error, substring string) {
		GinkgoHelper()
		Expect(apierrors.IsInvalid(err)).To(BeTrue(), "got %v", err)
		Expect(err.Error()).To(ContainSubstring(substring))
	}

	It("refuses a Crew that still sets spec.discussion.access, and says where it went", func() {
		refused(crew(func(spec map[string]interface{}) {
			spec["discussion"] = map[string]interface{}{"access": map[string]interface{}{"allowAnonymous": true}}
		}), "set spec.door.access on the namespace's Moot")
	})

	It("refuses spec.discussion.identity, spec.connectedAccounts and spec.network the same way", func() {
		refused(crew(func(spec map[string]interface{}) {
			spec["discussion"] = map[string]interface{}{"identity": map[string]interface{}{"exposeToAgents": true}}
		}), "spec.door.identity")
		refused(crew(func(spec map[string]interface{}) {
			spec["connectedAccounts"] = []interface{}{map[string]interface{}{"displayName": "Sample service"}}
		}), "spec.door.connectedAccounts")
		refused(crew(func(spec map[string]interface{}) {
			spec["network"] = map[string]interface{}{"allowedIngress": []interface{}{}}
		}), "spec.door.network")
	})

	It("accepts a Crew that sets none of them", func() {
		Expect(crew(func(spec map[string]interface{}) { spec["description"] = "plain-crew" })).To(Succeed())
	})

	It("accepts restrictTo by groups or by a connected account, and nothing wider", func() {
		withRestrict := func(rule map[string]interface{}) error {
			return crew(func(spec map[string]interface{}) {
				spec["discussion"] = map[string]interface{}{"restrictTo": rule}
			})
		}
		Expect(withRestrict(map[string]interface{}{"issuerGroups": []interface{}{groupStaff}})).To(Succeed())
		Expect(withRestrict(map[string]interface{}{"connectedAccount": celAccount})).To(Succeed())
		refused(withRestrict(map[string]interface{}{"anySignedIn": map[string]interface{}{}}), "restrictTo")
		refused(withRestrict(map[string]interface{}{"kubernetesRBAC": map[string]interface{}{}}), "restrictTo")
		refused(withRestrict(map[string]interface{}{"external": map[string]interface{}{"url": "https://pdp.example.org/x"}}), "restrictTo")
		refused(withRestrict(map[string]interface{}{}), "exactly one")
		refused(withRestrict(map[string]interface{}{
			"issuerGroups": []interface{}{groupStaff}, "connectedAccount": celAccount}), "exactly one")
	})
})

func TestTheCrewReportsWhichDoorServesIt(t *testing.T) {
	crew := &kubemootv1alpha1.Crew{}
	reconcileMootCondition(crew, nil)
	if c := meta.FindStatusCondition(crew.Status.Conditions, conditionTypeMoot); c == nil || c.Status != metav1.ConditionFalse || c.Reason != reasonMootDefaulted {
		t.Errorf("no Moot: %+v", c)
	}
	reconcileMootCondition(crew, &kubemootv1alpha1.Moot{})
	if c := meta.FindStatusCondition(crew.Status.Conditions, conditionTypeMoot); c.Status != metav1.ConditionTrue || c.Reason != reasonInMoot {
		t.Errorf("a Moot: %+v", c)
	}
	crew.Spec.Discussion = &kubemootv1alpha1.DiscussionConfig{Enabled: ptr.To(false)}
	reconcileMootCondition(crew, &kubemootv1alpha1.Moot{})
	if c := meta.FindStatusCondition(crew.Status.Conditions, conditionTypeMoot); c.Reason != reasonDiscussionDisabled {
		t.Errorf("disabled: %+v", c)
	}
}

func TestARestrictionIsReportedAsNarrowingAndNeverAsWidening(t *testing.T) {
	groups := func(g ...string) *kubemootv1alpha1.AskerRule { return &kubemootv1alpha1.AskerRule{IssuerGroups: g} }
	crewWith := func(rule *kubemootv1alpha1.AskerRule) *kubemootv1alpha1.Crew {
		return &kubemootv1alpha1.Crew{Spec: kubemootv1alpha1.CrewSpec{Discussion: &kubemootv1alpha1.DiscussionConfig{RestrictTo: rule}}}
	}
	moot := mootWithAccess("ns", &kubemootv1alpha1.DiscussionAccess{
		Askers: &kubemootv1alpha1.AskerRule{IssuerGroups: []string{groupStaff, "admins"}},
	})
	cases := map[string]struct {
		crew   *kubemootv1alpha1.Crew
		moot   *kubemootv1alpha1.Moot
		reason string
		status metav1.ConditionStatus
	}{
		"a subset of the Moot's groups narrows":  {crewWith(groups("admins")), moot, reasonNarrows, metav1.ConditionTrue},
		"a group the Moot never admits is named": {crewWith(groups("admins", "guests")), moot, reasonOutsideMoot, metav1.ConditionFalse},
		"no Moot applies nothing":                {crewWith(groups("admins")), nil, reasonNoMoot, metav1.ConditionFalse},
	}
	for name, c := range cases {
		reconcileRestriction(c.crew, c.moot)
		cond := meta.FindStatusCondition(c.crew.Status.Conditions, conditionTypeRestriction)
		if cond == nil || cond.Reason != c.reason || cond.Status != c.status {
			t.Errorf("%s: %+v", name, cond)
		}
	}
	none := &kubemootv1alpha1.Crew{}
	setCrewCondition(none, conditionTypeRestriction, metav1.ConditionTrue, reasonNarrows, "stale")
	reconcileRestriction(none, moot)
	if meta.FindStatusCondition(none.Status.Conditions, conditionTypeRestriction) != nil {
		t.Error("a crew with no restriction keeps a stale condition")
	}
}

// controllerRemoveFinalizers clears the Moot's finalizer so a test can delete it without the
// controller running.
func controllerRemoveFinalizers(m *kubemootv1alpha1.Moot) {
	m.Finalizers = nil
	Expect(k8sClient.Update(ctx, m)).To(Succeed())
}

// The door's pod template changes with the crews it serves, so the pod rolls onto the credential minted for the new list.
func TestTheDoorCrewsFingerprintFollowsTheCrewList(t *testing.T) {
	crew := func(name string, deleting bool) kubemootv1alpha1.Crew {
		c := kubemootv1alpha1.Crew{ObjectMeta: metav1.ObjectMeta{Name: name}}
		if deleting {
			now := metav1.Now()
			c.DeletionTimestamp = &now
		}
		return c
	}
	one := doorCrewsFingerprint([]kubemootv1alpha1.Crew{crew("a", false)})
	two := doorCrewsFingerprint([]kubemootv1alpha1.Crew{crew("b", false), crew("a", false)})
	if one == two {
		t.Error("a second crew does not change the fingerprint")
	}
	if two != doorCrewsFingerprint([]kubemootv1alpha1.Crew{crew("a", false), crew("b", false)}) {
		t.Error("the order of the list changes the fingerprint")
	}
	if one != doorCrewsFingerprint([]kubemootv1alpha1.Crew{crew("a", false), crew("b", true)}) {
		t.Error("a crew being deleted still counts")
	}
}
