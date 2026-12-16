/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package controller

import (
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// The Recruitment CRD keeps the request as it was made, ties each scope to what it names, and bounds the purpose.
var _ = Describe("Recruitment declarations", func() {
	newRec := func(name string, mutate func(*kubemootv1alpha1.RecruitmentSpec)) *kubemootv1alpha1.Recruitment {
		r := &kubemootv1alpha1.Recruitment{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: celNamespace}}
		r.Spec = kubemootv1alpha1.RecruitmentSpec{RequestID: "req-00000001", ThreadID: "t1", Crew: "table",
			Scope: kubemootv1alpha1.RecruitScopeAgent, Templates: []string{"reviewer"}, Purpose: "a second look",
			RequesterHash: kubemootv1alpha1.Digest("p")}
		if mutate != nil {
			mutate(&r.Spec)
		}
		return r
	}
	create := func(r *kubemootv1alpha1.Recruitment) error {
		err := k8sClient.Create(ctx, r)
		if err == nil {
			DeferCleanup(func() { _ = k8sClient.Delete(ctx, r) })
		}
		return err
	}

	It("takes a seat that names templates, and defaults the memory to moot", func() {
		r := newRec("rc-seat", nil)
		Expect(create(r)).To(Succeed())
		Expect(r.Spec.Memory).To(Equal(kubemootv1alpha1.RecruitmentMemoryMoot))
	})

	It("takes a sub-crew that names a definition", func() {
		Expect(create(newRec("rc-crew", func(s *kubemootv1alpha1.RecruitmentSpec) {
			s.Scope, s.Templates, s.Definition = kubemootv1alpha1.RecruitScopeCrew, nil, "scribe"
		}))).To(Succeed())
	})

	It("refuses a seat with no template, or with a definition", func() {
		Expect(create(newRec("rc-notemplate", func(s *kubemootv1alpha1.RecruitmentSpec) { s.Templates = nil }))).NotTo(Succeed())
		Expect(create(newRec("rc-both", func(s *kubemootv1alpha1.RecruitmentSpec) { s.Definition = "scribe" }))).NotTo(Succeed())
	})

	It("refuses a sub-crew with no definition, or with templates", func() {
		Expect(create(newRec("rc-nodef", func(s *kubemootv1alpha1.RecruitmentSpec) {
			s.Scope, s.Templates = kubemootv1alpha1.RecruitScopeCrew, nil
		}))).NotTo(Succeed())
		Expect(create(newRec("rc-crewtmpl", func(s *kubemootv1alpha1.RecruitmentSpec) {
			s.Scope, s.Definition = kubemootv1alpha1.RecruitScopeCrew, "scribe"
		}))).NotTo(Succeed())
	})

	It("refuses the archetype-only scope both on one request", func() {
		Expect(create(newRec("rc-scopeboth", func(s *kubemootv1alpha1.RecruitmentSpec) { s.Scope = "both" }))).NotTo(Succeed())
	})

	It("refuses a purpose of 513 characters and a requester that is not a digest", func() {
		Expect(create(newRec("rc-long", func(s *kubemootv1alpha1.RecruitmentSpec) { s.Purpose = strings.Repeat("x", 513) }))).NotTo(Succeed())
		Expect(create(newRec("rc-person", func(s *kubemootv1alpha1.RecruitmentSpec) { s.RequesterHash = "alice@example.org" }))).NotTo(Succeed())
		Expect(create(newRec("rc-edge", func(s *kubemootv1alpha1.RecruitmentSpec) { s.Purpose = strings.Repeat("x", 512) }))).To(Succeed())
	})

	It("refuses to change the request after it was made", func() {
		r := newRec("rc-immutable", nil)
		Expect(create(r)).To(Succeed())
		r.Spec.Purpose = "something else"
		Expect(k8sClient.Update(ctx, r)).NotTo(Succeed())
	})

	It("refuses to change a decision once it is made", func() {
		r := newRec("rc-decision", nil)
		Expect(create(r)).To(Succeed())
		r.Status.Decision = &kubemootv1alpha1.RecruitmentDecision{Outcome: kubemootv1alpha1.RecruitmentApprove, ApproverHash: kubemootv1alpha1.Digest("a")}
		Expect(k8sClient.Status().Update(ctx, r)).To(Succeed())
		r.Status.Decision.Outcome = kubemootv1alpha1.RecruitmentDecline
		Expect(k8sClient.Status().Update(ctx, r)).NotTo(Succeed())
	})
})
