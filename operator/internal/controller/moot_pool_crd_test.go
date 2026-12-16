/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package controller

import (
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// The Moot, Agent and MootArchetype CRDs in envtest: the bounds, the cross-field rules and the immutable
// template flag of the crew pool and its limits.
var _ = Describe("Moot crews, Agent template and archetype recruit declarations", func() {
	var counter int
	nextName := func(prefix string) string {
		counter++
		return prefix + "-" + time.Now().Format("150405") + "-" + string(rune('a'+counter%26)) + string(rune('a'+counter/26%26))
	}
	selector := &metav1.LabelSelector{MatchLabels: map[string]string{"pool": "yes"}}
	i32 := func(v int32) *int32 { return &v }
	i64 := func(v int64) *int64 { return &v }
	moot := func(crews *kubemootv1alpha1.MootCrews) error {
		m := &kubemootv1alpha1.Moot{ObjectMeta: metav1.ObjectMeta{Name: nextName("pool")}}
		m.Spec.Crews = crews
		err := k8sClient.Create(ctx, m)
		if err == nil {
			DeferCleanup(func() { _ = k8sClient.Delete(ctx, m) })
		}
		return err
	}
	limits := func(l kubemootv1alpha1.MootLimits) *kubemootv1alpha1.MootCrews {
		return &kubemootv1alpha1.MootCrews{Limits: &l}
	}
	formation := func(enabled bool, pool *kubemootv1alpha1.MootPool, l *kubemootv1alpha1.MootLimits) *kubemootv1alpha1.MootCrews {
		return &kubemootv1alpha1.MootCrews{Formation: &kubemootv1alpha1.MootFormation{Enabled: enabled}, Pool: pool, Limits: l}
	}

	It("takes a Moot with a pool, limits, a budget and formation on", func() {
		Expect(moot(&kubemootv1alpha1.MootCrews{
			Pool: &kubemootv1alpha1.MootPool{Templates: selector},
			Limits: &kubemootv1alpha1.MootLimits{MaxCrews: i32(3), MaxAgentsPerCrew: i32(4), MaxDepth: i32(2),
				Budget: &kubemootv1alpha1.MootBudget{Window: &metav1.Duration{Duration: time.Hour}, Tokens: i64(1000), AcceleratorSeconds: i64(60)}},
			Formation: &kubemootv1alpha1.MootFormation{Enabled: true, Approval: kubemootv1alpha1.FormationApprovalAdmin},
		})).To(Succeed())
	})

	It("takes a Moot with an empty crews block and defaults formation to off", func() {
		m := &kubemootv1alpha1.Moot{ObjectMeta: metav1.ObjectMeta{Name: nextName("empty")}}
		m.Spec.Crews = &kubemootv1alpha1.MootCrews{Formation: &kubemootv1alpha1.MootFormation{}}
		Expect(k8sClient.Create(ctx, m)).To(Succeed())
		DeferCleanup(func() { _ = k8sClient.Delete(ctx, m) })
		Expect(m.Spec.Crews.Formation.Enabled).To(BeFalse())
	})

	It("refuses a limit outside its bounds", func() {
		for _, l := range []kubemootv1alpha1.MootLimits{
			{MaxCrews: i32(-1)}, {MaxCrews: i32(257)},
			{MaxAgentsPerCrew: i32(0)}, {MaxAgentsPerCrew: i32(65)},
			{MaxDepth: i32(0)}, {MaxDepth: i32(6)},
		} {
			Expect(moot(limits(l))).NotTo(Succeed(), "%+v", l)
		}
		Expect(moot(limits(kubemootv1alpha1.MootLimits{MaxCrews: i32(0), MaxAgentsPerCrew: i32(1), MaxDepth: i32(1)}))).To(Succeed())
		Expect(moot(limits(kubemootv1alpha1.MootLimits{MaxCrews: i32(256), MaxAgentsPerCrew: i32(64)}))).To(Succeed())
	})

	It("refuses a budget with neither tokens nor acceleratorSeconds, and a figure below 1", func() {
		Expect(moot(limits(kubemootv1alpha1.MootLimits{Budget: &kubemootv1alpha1.MootBudget{}}))).NotTo(Succeed())
		Expect(moot(limits(kubemootv1alpha1.MootLimits{Budget: &kubemootv1alpha1.MootBudget{
			Window: &metav1.Duration{Duration: time.Hour}}}))).NotTo(Succeed())
		Expect(moot(limits(kubemootv1alpha1.MootLimits{Budget: &kubemootv1alpha1.MootBudget{Tokens: i64(0)}}))).NotTo(Succeed())
		Expect(moot(limits(kubemootv1alpha1.MootLimits{Budget: &kubemootv1alpha1.MootBudget{AcceleratorSeconds: i64(-5)}}))).NotTo(Succeed())
		Expect(moot(limits(kubemootv1alpha1.MootLimits{Budget: &kubemootv1alpha1.MootBudget{AcceleratorSeconds: i64(1)}}))).To(Succeed())
	})

	It("refuses a budget window outside one minute to 720 hours", func() {
		for _, d := range []time.Duration{0, 30 * time.Second, 721 * time.Hour} {
			Expect(moot(limits(kubemootv1alpha1.MootLimits{Budget: &kubemootv1alpha1.MootBudget{
				Window: &metav1.Duration{Duration: d}, Tokens: i64(1)}}))).NotTo(Succeed(), "%s", d)
		}
		for _, d := range []time.Duration{time.Minute, 720 * time.Hour} {
			Expect(moot(limits(kubemootv1alpha1.MootLimits{Budget: &kubemootv1alpha1.MootBudget{
				Window: &metav1.Duration{Duration: d}, Tokens: i64(1)}}))).To(Succeed(), "%s", d)
		}
	})

	It("refuses formation on with no template selector, and takes an empty selector", func() {
		Expect(moot(formation(true, nil, nil))).NotTo(Succeed())
		Expect(moot(formation(true, &kubemootv1alpha1.MootPool{}, nil))).NotTo(Succeed())
		Expect(moot(formation(true, &kubemootv1alpha1.MootPool{Templates: &metav1.LabelSelector{}}, nil))).To(Succeed())
		Expect(moot(formation(false, nil, nil))).To(Succeed())
	})

	It("refuses maxDepth above 1 without formation, and takes it with formation on", func() {
		deep := &kubemootv1alpha1.MootLimits{MaxDepth: i32(3)}
		Expect(moot(formation(false, nil, deep))).NotTo(Succeed())
		Expect(moot(limits(*deep))).NotTo(Succeed())
		Expect(moot(formation(true, &kubemootv1alpha1.MootPool{Templates: selector}, deep))).To(Succeed())
		Expect(moot(limits(kubemootv1alpha1.MootLimits{MaxDepth: i32(1)}))).To(Succeed())
	})

	It("refuses an approval mode that is not none, asker or admin", func() {
		Expect(moot(&kubemootv1alpha1.MootCrews{Formation: &kubemootv1alpha1.MootFormation{Approval: "everyone"}})).NotTo(Succeed())
		Expect(moot(&kubemootv1alpha1.MootCrews{Formation: &kubemootv1alpha1.MootFormation{Approval: kubemootv1alpha1.FormationApprovalNone}})).To(Succeed())
	})

	It("lets a live Moot's limits change", func() {
		m := &kubemootv1alpha1.Moot{ObjectMeta: metav1.ObjectMeta{Name: nextName("live")}}
		m.Spec.Crews = limits(kubemootv1alpha1.MootLimits{MaxCrews: i32(8)})
		Expect(k8sClient.Create(ctx, m)).To(Succeed())
		DeferCleanup(func() { _ = k8sClient.Delete(ctx, m) })
		m.Spec.Crews.Limits.MaxCrews = i32(1)
		Expect(k8sClient.Update(ctx, m)).To(Succeed())
	})

	Describe("Agent spec.template", func() {
		agent := func(template bool) *kubemootv1alpha1.Agent {
			return &kubemootv1alpha1.Agent{
				ObjectMeta: metav1.ObjectMeta{Name: nextName("tmpl"), Namespace: celNamespace},
				Spec:       kubemootv1alpha1.AgentSpec{Template: template},
			}
		}
		It("defaults to false and cannot be flipped either way", func() {
			live, tmpl := agent(false), agent(true)
			Expect(k8sClient.Create(ctx, live)).To(Succeed())
			Expect(k8sClient.Create(ctx, tmpl)).To(Succeed())
			DeferCleanup(func() { _ = k8sClient.Delete(ctx, live); _ = k8sClient.Delete(ctx, tmpl) })
			Expect(live.Spec.Template).To(BeFalse())
			live.Spec.Template = true
			Expect(k8sClient.Update(ctx, live)).NotTo(Succeed())
			tmpl.Spec.Template = false
			Expect(k8sClient.Update(ctx, tmpl)).NotTo(Succeed())
		})
	})

	Describe("MootArchetype spec.recruit", func() {
		archetype := func(r *kubemootv1alpha1.ArchetypeRecruit, signals ...string) error {
			a := &kubemootv1alpha1.MootArchetype{ObjectMeta: metav1.ObjectMeta{Name: nextName("recruit")}}
			a.Spec.Phases = []kubemootv1alpha1.ArchetypePhase{{Name: "triaging"}}
			for _, s := range signals {
				a.Spec.Signals = append(a.Spec.Signals, kubemootv1alpha1.ArchetypeSignal{Name: s, Meaning: "m"})
			}
			a.Spec.Recruit = r
			err := k8sClient.Create(ctx, a)
			if err == nil {
				DeferCleanup(func() { _ = k8sClient.Delete(ctx, a) })
			}
			return err
		}
		It("takes no block, never, and gap naming a declared signal", func() {
			Expect(archetype(nil)).To(Succeed())
			Expect(archetype(&kubemootv1alpha1.ArchetypeRecruit{When: kubemootv1alpha1.RecruitWhenNever})).To(Succeed())
			Expect(archetype(&kubemootv1alpha1.ArchetypeRecruit{When: kubemootv1alpha1.RecruitWhenGap, Signal: "gap",
				Scope: kubemootv1alpha1.ArchetypeRecruitScope("crew"), MaxPerDiscussion: i32(4)}, "agree", "gap")).To(Succeed())
		})
		It("takes the scopes agent and crew as before, and both", func() {
			for _, scope := range []string{"agent", "crew", "both"} {
				Expect(archetype(&kubemootv1alpha1.ArchetypeRecruit{When: kubemootv1alpha1.RecruitWhenGap, Signal: "gap",
					Scope: kubemootv1alpha1.ArchetypeRecruitScope(scope)}, "gap")).To(Succeed(), scope)
			}
		})
		It("refuses gap with no signal, or a signal that names none of spec.signals", func() {
			Expect(archetype(&kubemootv1alpha1.ArchetypeRecruit{When: kubemootv1alpha1.RecruitWhenGap}, "gap")).NotTo(Succeed())
			Expect(archetype(&kubemootv1alpha1.ArchetypeRecruit{When: kubemootv1alpha1.RecruitWhenGap, Signal: "missing"}, "gap")).NotTo(Succeed())
			Expect(archetype(&kubemootv1alpha1.ArchetypeRecruit{When: kubemootv1alpha1.RecruitWhenGap, Signal: "gap"})).NotTo(Succeed())
		})
		It("refuses an unknown when or scope and a maxPerDiscussion outside 0 to 4", func() {
			Expect(archetype(&kubemootv1alpha1.ArchetypeRecruit{When: "always"})).NotTo(Succeed())
			Expect(archetype(&kubemootv1alpha1.ArchetypeRecruit{Scope: "team"})).NotTo(Succeed())
			Expect(archetype(&kubemootv1alpha1.ArchetypeRecruit{MaxPerDiscussion: i32(5)})).NotTo(Succeed())
			Expect(archetype(&kubemootv1alpha1.ArchetypeRecruit{MaxPerDiscussion: i32(-1)})).NotTo(Succeed())
			Expect(archetype(&kubemootv1alpha1.ArchetypeRecruit{MaxPerDiscussion: i32(0)})).To(Succeed())
		})
	})
})
