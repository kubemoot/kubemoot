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

// A Moot's deletion never waits on its own store: a crew retiring while its Moot or namespace is going
// does not promote its facts, a crew whose store is gone or gave up rolling out does not either, and a crew whose
// store is starting, or up but failing, keeps retrying.
var _ = Describe("Crew deletion while its Moot is going", func() {
	ctx := context.Background()
	const crewName = "retiring"

	// scene makes a namespace with a crew that has its finalizer and a Moot that owns the namespace
	// (when withMoot), and returns the reconciler whose store fails every promotion.
	scene := func(ns string, withMoot bool) (*CrewReconciler, *fakeRetirement, *events.FakeRecorder) {
		Expect(k8sClient.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns}})).To(Succeed())
		if withMoot {
			moot := &aiv1alpha1.Moot{ObjectMeta: metav1.ObjectMeta{Name: ns, Finalizers: []string{"test/hold"}}}
			Expect(k8sClient.Create(ctx, moot)).To(Succeed())
			moot.Status.Namespace = ns
			Expect(k8sClient.Status().Update(ctx, moot)).To(Succeed())
			DeferCleanup(func() {
				held := &aiv1alpha1.Moot{}
				if k8sClient.Get(ctx, types.NamespacedName{Name: ns}, held) == nil {
					held.Finalizers = nil
					Expect(k8sClient.Update(ctx, held)).To(Succeed())
				}
			})
		}
		Expect(k8sClient.Create(ctx, &aiv1alpha1.Crew{ObjectMeta: metav1.ObjectMeta{Name: crewName, Namespace: ns},
			Spec: aiv1alpha1.CrewSpec{Description: "retiring"}})).To(Succeed())
		store := &fakeRetirement{namespace: ns, promoteErr: fmt.Errorf("store unavailable")}
		rec := events.NewFakeRecorder(8)
		r := &CrewReconciler{Client: k8sClient, Scheme: k8sClient.Scheme(), ConfigCache: NewConfigCache(),
			MemoryStore: fixedStore[CrewRetirement](store), Recorder: rec}
		key := types.NamespacedName{Name: crewName, Namespace: ns}
		_, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: key}) // adds the finalizer
		Expect(err).NotTo(HaveOccurred())
		return r, store, rec
	}
	retire := func(r *CrewReconciler, ns string) reconcile.Result {
		crew := &aiv1alpha1.Crew{}
		key := types.NamespacedName{Name: crewName, Namespace: ns}
		Expect(k8sClient.Get(ctx, key, crew)).To(Succeed())
		Expect(k8sClient.Delete(ctx, crew)).To(Succeed())
		res, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: key})
		Expect(err).NotTo(HaveOccurred())
		return res
	}
	crewGone := func(ns string) bool {
		err := k8sClient.Get(ctx, types.NamespacedName{Name: crewName, Namespace: ns}, &aiv1alpha1.Crew{})
		return errors.IsNotFound(err)
	}
	sawEvent := func(rec *events.FakeRecorder, reason string) bool {
		for {
			select {
			case e := <-rec.Events:
				if strings.Contains(e, reason) {
					return true
				}
			default:
				return false
			}
		}
	}

	// storeDeployment makes the Moot store's Deployment with the given number of available replicas.
	storeDeployment := func(ns string, available int32, conds ...appsv1.DeploymentCondition) {
		labels := map[string]string{"app": MootStoreName}
		dep := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: MootStoreName, Namespace: ns},
			Spec: appsv1.DeploymentSpec{Selector: &metav1.LabelSelector{MatchLabels: labels},
				Template: corev1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: labels},
					Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "store", Image: "store:test"}}}}}}
		Expect(k8sClient.Create(ctx, dep)).To(Succeed())
		dep.Status.Replicas = 1
		dep.Status.ReadyReplicas = available
		dep.Status.Conditions = conds
		dep.Status.AvailableReplicas = available
		Expect(k8sClient.Status().Update(ctx, dep)).To(Succeed())
	}
	crewMessage := func(ns string) string {
		crew := &aiv1alpha1.Crew{}
		Expect(k8sClient.Get(ctx, types.NamespacedName{Name: crewName, Namespace: ns}, crew)).To(Succeed())
		return crew.Status.Message
	}

	It("keeps retrying while the Moot is live and its store is unavailable", func() {
		const ns = "ending-live"
		r, store, rec := scene(ns, true)
		storeDeployment(ns, 1) // the store is up but its promotion fails: worth the wait
		res := retire(r, ns)
		Expect(res.RequeueAfter).To(BeNumerically(">", 0))
		Expect(crewGone(ns)).To(BeFalse(), "a live Moot's store coming back is worth the wait")
		Expect(store.calls).To(ContainElement("promote " + crewName))
		Expect(sawEvent(rec, "MemoryPromotionFailed")).To(BeTrue())
	})

	exceeded := appsv1.DeploymentCondition{Type: appsv1.DeploymentProgressing, Status: corev1.ConditionFalse,
		Reason: "ProgressDeadlineExceeded"}
	starting := appsv1.DeploymentCondition{Type: appsv1.DeploymentProgressing, Status: corev1.ConditionTrue,
		Reason: "ReplicaSetUpdated"}

	It("keeps retrying while the store is starting with no available replica", func() {
		const ns = "ending-store-starting"
		r, store, _ := scene(ns, true)
		storeDeployment(ns, 0, starting)
		res := retire(r, ns)
		Expect(res.RequeueAfter).To(BeNumerically(">", 0))
		Expect(crewGone(ns)).To(BeFalse(), "a store that is still coming up gets the facts once it is available")
		Expect(store.calls).To(ContainElement("promote " + crewName))
	})

	It("skips promotion, says why on the Crew and finishes when the store's rollout exceeded its deadline", func() {
		const ns = "ending-store-down"
		r, store, rec := scene(ns, true)
		storeDeployment(ns, 0, exceeded)
		retire(r, ns)
		Expect(crewGone(ns)).To(BeTrue(), "a store that never came up must not hold the crew")
		Expect(store.calls).To(BeEmpty(), "a store with no replica is never asked")
		Expect(sawEvent(rec, "MemoryPromotionSkipped")).To(BeTrue())
	})

	It("records the skipped promotion in the Crew status while the crew is held", func() {
		const ns = "ending-store-down-status"
		r, _, _ := scene(ns, true)
		storeDeployment(ns, 0, exceeded)
		held := &aiv1alpha1.Crew{}
		key := types.NamespacedName{Name: crewName, Namespace: ns}
		Expect(k8sClient.Get(ctx, key, held)).To(Succeed())
		held.Finalizers = append(held.Finalizers, "test/hold")
		Expect(k8sClient.Update(ctx, held)).To(Succeed())
		retire(r, ns)
		Expect(crewMessage(ns)).To(And(ContainSubstring("not moved"), ContainSubstring("progress deadline")))
		Expect(k8sClient.Get(ctx, key, held)).To(Succeed())
		held.Finalizers = nil
		Expect(k8sClient.Update(ctx, held)).To(Succeed())
	})

	It("skips promotion and finishes when the store Deployment does not exist", func() {
		const ns = "ending-store-missing"
		r, store, rec := scene(ns, true)
		retire(r, ns)
		Expect(crewGone(ns)).To(BeTrue())
		Expect(store.calls).To(BeEmpty())
		Expect(sawEvent(rec, "MemoryPromotionSkipped")).To(BeTrue())
	})

	It("skips promotion and finishes when the Moot has a deletion timestamp", func() {
		const ns = "ending-moot-deleting"
		r, store, rec := scene(ns, true)
		moot := &aiv1alpha1.Moot{}
		Expect(k8sClient.Get(ctx, types.NamespacedName{Name: ns}, moot)).To(Succeed())
		Expect(k8sClient.Delete(ctx, moot)).To(Succeed()) // held by its finalizer: deleting
		retire(r, ns)
		Expect(crewGone(ns)).To(BeTrue())
		Expect(store.calls).To(BeEmpty(), "a store that goes with its Moot is never asked")
		Expect(sawEvent(rec, "MemoryPromotionSkipped")).To(BeTrue(), "the skip is said in an event")
	})

	It("skips promotion and finishes when the namespace is terminating", func() {
		const ns = "ending-ns-terminating"
		r, store, rec := scene(ns, true)
		Expect(k8sClient.Delete(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns}})).To(Succeed())
		retire(r, ns)
		Expect(crewGone(ns)).To(BeTrue())
		Expect(store.calls).To(BeEmpty())
		Expect(sawEvent(rec, "MemoryPromotionSkipped")).To(BeTrue())
	})

	It("skips promotion and finishes when the Moot no longer exists", func() {
		const ns = "ending-moot-gone"
		r, store, rec := scene(ns, false)
		retire(r, ns)
		Expect(crewGone(ns)).To(BeTrue())
		Expect(store.calls).To(BeEmpty())
		Expect(sawEvent(rec, "MemoryPromotionSkipped")).To(BeTrue())
	})
})
