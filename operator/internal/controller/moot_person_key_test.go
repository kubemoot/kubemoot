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

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/pkg/identity"
)

var _ = Describe("The Moot's person assertion key", func() {
	var ns string

	reconcileMoot := func() {
		GinkgoHelper()
		r := &MootReconciler{Client: k8sClient, Scheme: k8sClient.Scheme(), ConfigCache: NewConfigCache()}
		_, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{
			Namespace: ns, Name: kubemootv1alpha1.MootName}})
		Expect(err).NotTo(HaveOccurred())
	}
	keySecret := func() *corev1.Secret {
		GinkgoHelper()
		s := &corev1.Secret{}
		Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: ns, Name: personKeySecretName}, s)).To(Succeed())
		return s
	}
	published := func() *corev1.ConfigMap {
		cm := &corev1.ConfigMap{}
		err := k8sClient.Get(ctx, types.NamespacedName{Namespace: operatorNamespace(), Name: PersonKeyConfigMapName(ns)}, cm)
		if apierrors.IsNotFound(err) {
			return nil
		}
		Expect(err).NotTo(HaveOccurred())
		return cm
	}

	BeforeEach(func() {
		n := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{GenerateName: "pkey-"}}
		Expect(k8sClient.Create(ctx, n)).To(Succeed())
		ns = n.Name
		Expect(k8sClient.Create(ctx, &kubemootv1alpha1.Moot{
			ObjectMeta: metav1.ObjectMeta{Name: kubemootv1alpha1.MootName, Namespace: ns}})).To(Succeed())
		if err := k8sClient.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: operatorNamespace()}}); err != nil {
			Expect(apierrors.IsAlreadyExists(err)).To(BeTrue())
		}
	})

	It("makes a key for the Moot, keeps it, and publishes only the public half to the store", func() {
		reconcileMoot()
		s := keySecret()
		priv, pub := string(s.Data[personKeyPrivate]), string(s.Data[personKeyPublic])
		derived, err := identity.PublicKeyOf(priv)
		Expect(err).NotTo(HaveOccurred())
		Expect(pub).To(Equal(derived))
		cm := published()
		Expect(cm).NotTo(BeNil())
		Expect(cm.Data).To(HaveLen(1))
		Expect(cm.Data[personKeyPublic]).To(Equal(pub), "the store reads the public half, never the private one")

		reconcileMoot()
		Expect(string(keySecret().Data[personKeyPrivate])).To(Equal(priv), "a running door keeps signing what the store accepts")
	})

	It("repairs a lost public half from the private one and replaces a private key that cannot be read", func() {
		reconcileMoot()
		s := keySecret()
		priv := string(s.Data[personKeyPrivate])
		delete(s.Data, personKeyPublic)
		Expect(k8sClient.Update(ctx, s)).To(Succeed())
		reconcileMoot()
		Expect(string(keySecret().Data[personKeyPrivate])).To(Equal(priv))
		Expect(keySecret().Data).To(HaveKey(personKeyPublic))

		s = keySecret()
		s.Data[personKeyPrivate] = []byte("not a key")
		Expect(k8sClient.Update(ctx, s)).To(Succeed())
		reconcileMoot()
		_, err := identity.NewPersonSigner(string(keySecret().Data[personKeyPrivate]), ns, nil)
		Expect(err).NotTo(HaveOccurred())
		Expect(published().Data[personKeyPublic]).To(Equal(string(keySecret().Data[personKeyPublic])))
	})

	It("mounts the private key into the Moot's door and tells the door where it is", func() {
		reconcileMoot()
		d := &appsv1.Deployment{}
		Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: ns, Name: mootDoorGatewayName}, d)).To(Succeed())
		c := d.Spec.Template.Spec.Containers[0]
		Expect(envText(c.Env, identity.EnvPersonKeyFile)).To(Equal(personKeyMountDir + "/" + personKeyPrivate))
		var mounted bool
		for _, m := range c.VolumeMounts {
			mounted = mounted || (m.Name == personKeyVolume && m.ReadOnly && m.MountPath == personKeyMountDir)
		}
		Expect(mounted).To(BeTrue())
		var v *corev1.Volume
		for i := range d.Spec.Template.Spec.Volumes {
			if d.Spec.Template.Spec.Volumes[i].Name == personKeyVolume {
				v = &d.Spec.Template.Spec.Volumes[i]
			}
		}
		Expect(v).NotTo(BeNil())
		Expect(v.Secret.Items).To(HaveLen(1), "only the private half is mounted")
	})

	It("rolls the door when the key is replaced, so it signs with the key the store accepts", func() {
		reconcileMoot()
		fingerprint := func() string {
			d := &appsv1.Deployment{}
			Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: ns, Name: mootDoorGatewayName}, d)).To(Succeed())
			return d.Spec.Template.Annotations[personKeyAnnotation]
		}
		before := fingerprint()
		Expect(before).NotTo(BeEmpty())
		reconcileMoot()
		Expect(fingerprint()).To(Equal(before), "an unchanged key leaves the door alone")
		s := keySecret()
		s.Data[personKeyPrivate] = []byte("not a key")
		Expect(k8sClient.Update(ctx, s)).To(Succeed())
		reconcileMoot()
		Expect(fingerprint()).NotTo(Equal(before))
	})

	It("removes the published key when the Moot is deleted", func() {
		reconcileMoot()
		Expect(published()).NotTo(BeNil())
		moot := &kubemootv1alpha1.Moot{}
		Expect(k8sClient.Get(ctx, mootKey(ns), moot)).To(Succeed())
		Expect(k8sClient.Delete(ctx, moot)).To(Succeed())
		reconcileMoot()
		Expect(published()).To(BeNil())
	})

	It("gives a crew's own door no key", func() {
		crew := &kubemootv1alpha1.Crew{ObjectMeta: metav1.ObjectMeta{Name: "alone", Namespace: ns}}
		spec := (&CrewReconciler{ConfigCache: NewConfigCache()}).buildDeployment(crew)
		applyPersonKey(&spec.Spec.Template.Spec, crewDoor(crew))
		Expect(envText(spec.Spec.Template.Spec.Containers[0].Env, identity.EnvPersonKeyFile)).To(BeEmpty())
	})
})
