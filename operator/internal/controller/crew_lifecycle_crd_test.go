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

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// The Crew CRD makes a crew standing unless it says otherwise, keeps the mode for the crew's life,
// and asks an ephemeral crew for the purpose the ledger records.
var _ = Describe("Crew lifecycle declarations", func() {
	const purpose = "compare two quotes"
	newCrew := func(name string, l *kubemootv1alpha1.CrewLifecycle, purpose string) *kubemootv1alpha1.Crew {
		c := &kubemootv1alpha1.Crew{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: celNamespace}}
		c.Spec.Lifecycle, c.Spec.Purpose = l, purpose
		return c
	}
	create := func(c *kubemootv1alpha1.Crew) error {
		err := k8sClient.Create(ctx, c)
		if err == nil {
			DeferCleanup(func() { _ = k8sClient.Delete(ctx, c) })
		}
		return err
	}
	ephemeral := func() *kubemootv1alpha1.CrewLifecycle {
		return &kubemootv1alpha1.CrewLifecycle{Mode: kubemootv1alpha1.CrewLifecycleEphemeral}
	}

	It("defaults a lifecycle with no mode to standing", func() {
		c := newCrew("lc-default", &kubemootv1alpha1.CrewLifecycle{}, "")
		Expect(create(c)).To(Succeed())
		Expect(c.Spec.Lifecycle.Mode).To(Equal(kubemootv1alpha1.CrewLifecycleStanding))
	})

	It("takes an ephemeral crew with a purpose, an idle window and a former's hash", func() {
		l := ephemeral()
		l.IdleWindow = &metav1.Duration{Duration: 90_000_000_000}
		l.FormerHash = kubemootv1alpha1.HashFormer("alice@example.org")
		Expect(create(newCrew("lc-ephemeral", l, purpose))).To(Succeed())
	})

	It("refuses an ephemeral crew with no purpose", func() {
		Expect(create(newCrew("lc-nopurpose", ephemeral(), ""))).NotTo(Succeed())
	})

	It("refuses a standing crew that declares an idle window, a parent or a former", func() {
		for _, l := range []*kubemootv1alpha1.CrewLifecycle{
			{IdleWindow: &metav1.Duration{Duration: 60_000_000_000}},
			{Parent: "lead"},
			{FormerHash: kubemootv1alpha1.HashFormer("x")},
		} {
			Expect(create(newCrew("lc-standing-bad", l, ""))).NotTo(Succeed())
		}
	})

	It("refuses a former that is not a SHA-256 in hexadecimal", func() {
		l := ephemeral()
		l.FormerHash = "alice@example.org"
		Expect(create(newCrew("lc-former", l, purpose))).NotTo(Succeed())
	})

	It("refuses to change the mode of a crew, either way", func() {
		standing := newCrew("lc-fixed-standing", nil, "")
		Expect(create(standing)).To(Succeed())
		standing.Spec.Purpose, standing.Spec.Lifecycle = purpose, ephemeral()
		Expect(k8sClient.Update(ctx, standing)).NotTo(Succeed())

		eph := newCrew("lc-fixed-ephemeral", ephemeral(), purpose)
		Expect(create(eph)).To(Succeed())
		eph.Spec.Lifecycle = &kubemootv1alpha1.CrewLifecycle{Mode: kubemootv1alpha1.CrewLifecycleStanding}
		Expect(k8sClient.Update(ctx, eph)).NotTo(Succeed())
	})

	It("lets an ephemeral crew change its idle window", func() {
		c := newCrew("lc-window", ephemeral(), purpose)
		Expect(create(c)).To(Succeed())
		c.Spec.Lifecycle.IdleWindow = &metav1.Duration{Duration: 300_000_000_000}
		Expect(k8sClient.Update(ctx, c)).To(Succeed())
	})
})
