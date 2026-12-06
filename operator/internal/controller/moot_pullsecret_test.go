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

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

const startingDoor = "The door is starting."

// A Moot's namespace gets the registry pull secret when the namespace exists, so the door and the store can
// pull their images with no Crew in it; and the Moot's Ready condition names why a pod does not start.
var _ = Describe("A Moot's namespace and its pods", func() {
	var counter int
	uniqueName := func() string {
		counter++
		return fmt.Sprintf("pull%d-%d", GinkgoParallelProcess(), counter)
	}
	// pullSecretCache is an install whose KubemootConfig names the registry pull secret.
	pullSecretCache := func(secret string) *ConfigCache {
		cache := NewConfigCache()
		cache.Update(&kubemootv1alpha1.KubemootConfig{Spec: kubemootv1alpha1.KubemootConfigSpec{
			Defaults: kubemootv1alpha1.DefaultConfig{ImagePullSecrets: []corev1.LocalObjectReference{{Name: secret}}}}})
		return cache
	}
	// sourceSecret puts the registry secret in the operator's namespace, where it is copied from.
	sourceSecret := func(name string) {
		GinkgoHelper()
		op := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: operatorNamespace()}}
		if err := k8sClient.Create(ctx, op); err != nil && !apierrors.IsAlreadyExists(err) {
			Expect(err).NotTo(HaveOccurred())
		}
		Expect(k8sClient.Create(ctx, &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: operatorNamespace()},
			Type:       corev1.SecretTypeDockerConfigJson,
			Data:       map[string][]byte{corev1.DockerConfigJsonKey: []byte(`{"auths":{}}`)},
		})).To(Succeed())
	}
	reconcileMoot := func(r *MootReconciler, name string) {
		GinkgoHelper()
		_, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: name}})
		Expect(err).NotTo(HaveOccurred())
	}

	It("copies the pull secret into the namespace the Moot creates, before any Crew exists", func() {
		name, secret := uniqueName(), uniqueName()+"-registry"
		sourceSecret(secret)
		Expect(k8sClient.Create(ctx, &kubemootv1alpha1.Moot{ObjectMeta: metav1.ObjectMeta{Name: name}})).To(Succeed())
		r := &MootReconciler{Client: k8sClient, Scheme: k8sClient.Scheme(), ConfigCache: pullSecretCache(secret)}

		reconcileMoot(r, name)

		copied := &corev1.Secret{}
		Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: name, Name: secret}, copied)).To(Succeed(),
			"the namespace exists, so the secret is copied: no Crew and no timer is needed")
		Expect(copied.Labels).To(HaveKeyWithValue(labelReplicatedFrom, operatorNamespace()))
		crews := &kubemootv1alpha1.CrewList{}
		Expect(k8sClient.List(ctx, crews)).To(Succeed())
		for _, c := range crews.Items {
			Expect(c.Namespace).NotTo(Equal(name), "the namespace holds no Crew")
		}
	})

	It("says why the door's pod does not start in the Moot's Ready condition", func() {
		ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{GenerateName: "door-fault-"}}
		Expect(k8sClient.Create(ctx, ns)).To(Succeed())
		Expect(k8sClient.Create(ctx, adoptingMoot(ns.Name, kubemootv1alpha1.MootSpec{}))).To(Succeed())
		r := &MootReconciler{Client: k8sClient, Scheme: k8sClient.Scheme(), ConfigCache: NewConfigCache()}
		ready := func() *metav1.Condition {
			moot := &kubemootv1alpha1.Moot{}
			Expect(k8sClient.Get(ctx, types.NamespacedName{Name: ns.Name}, moot)).To(Succeed())
			return meta.FindStatusCondition(moot.Status.Conditions, kubemootv1alpha1.MootConditionReady)
		}

		reconcileMoot(r, ns.Name)
		Expect(ready().Message).To(Equal(startingDoor), "a pod that is only starting has no cause to name")

		pod := &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: "door-pod", Namespace: ns.Name,
				Labels: mootDoor(&kubemootv1alpha1.Moot{ObjectMeta: metav1.ObjectMeta{Name: ns.Name},
					Status: kubemootv1alpha1.MootStatus{Namespace: ns.Name}}).labels()},
			Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: accountGatewayContainer, Image: "registry.invalid/gateway:1"}}},
		}
		Expect(k8sClient.Create(ctx, pod)).To(Succeed())
		pod.Status.ContainerStatuses = []corev1.ContainerStatus{{Name: accountGatewayContainer,
			State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: waitImagePullBackOff}}}}
		Expect(k8sClient.Status().Update(ctx, pod)).To(Succeed())

		reconcileMoot(r, ns.Name)
		Expect(ready().Status).To(Equal(metav1.ConditionFalse))
		Expect(ready().Message).To(ContainSubstring("container " + accountGatewayContainer + " is " + waitImagePullBackOff))
	})
})
