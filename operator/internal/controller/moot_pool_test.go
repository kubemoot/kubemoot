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
	"errors"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

const (
	poolNS         = "pool-team"
	poolDefinition = "scribe"
	poolTemplate   = "reviewer-template"
	poolLabelKey   = "pool"
	poolLabelValue = "yes"
)

func poolPtr[T any](v T) *T { return &v }

// poolMoot is a Moot that owns poolNS with formation on and the pool selecting the labelled templates.
func poolMoot(mutate func(*kubemootv1alpha1.MootCrews)) *kubemootv1alpha1.Moot {
	m := mootIn(poolNS)
	m.Spec.Crews = &kubemootv1alpha1.MootCrews{
		Pool:      &kubemootv1alpha1.MootPool{Templates: &metav1.LabelSelector{MatchLabels: map[string]string{poolLabelKey: poolLabelValue}}},
		Formation: &kubemootv1alpha1.MootFormation{Enabled: true, Approval: kubemootv1alpha1.FormationApprovalNone},
	}
	if mutate != nil {
		mutate(m.Spec.Crews)
	}
	return m
}

func poolCrew(name, parent string, ephemeral bool) *kubemootv1alpha1.Crew {
	c := &kubemootv1alpha1.Crew{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: poolNS}}
	if ephemeral {
		c.Spec.Lifecycle = &kubemootv1alpha1.CrewLifecycle{Mode: kubemootv1alpha1.CrewLifecycleEphemeral, Parent: parent}
	}
	return c
}

func poolSuite(crew string, phase kubemootv1alpha1.CrewFitnessSuitePhase, done int32) *kubemootv1alpha1.CrewFitnessSuite {
	return &kubemootv1alpha1.CrewFitnessSuite{
		ObjectMeta: metav1.ObjectMeta{Name: crew + "-suite", Namespace: poolNS},
		Spec:       kubemootv1alpha1.CrewFitnessSuiteSpec{CrewRef: crew},
		Status:     kubemootv1alpha1.CrewFitnessSuiteStatus{Phase: phase, IterationsCompleted: done},
	}
}

func poolTemplateAgent(labelled bool) *kubemootv1alpha1.Agent {
	a := &kubemootv1alpha1.Agent{ObjectMeta: metav1.ObjectMeta{Name: poolTemplate, Namespace: poolNS}}
	a.Spec.Template = true
	if labelled {
		a.Labels = map[string]string{poolLabelKey: poolLabelValue}
	}
	return a
}

func poolQuota(hard, used int64) *corev1.ResourceQuota {
	return &corev1.ResourceQuota{ObjectMeta: metav1.ObjectMeta{Name: "q", Namespace: poolNS},
		Status: corev1.ResourceQuotaStatus{
			Hard: corev1.ResourceList{"pods": *resource.NewQuantity(hard, resource.DecimalSI)},
			Used: corev1.ResourceList{"pods": *resource.NewQuantity(used, resource.DecimalSI)}}}
}

// baseObjects are what a formation needs to pass: the definition and its completed suite.
func baseObjects() []client.Object {
	return []client.Object{poolCrew(poolDefinition, "", false), poolSuite(poolDefinition, kubemootv1alpha1.CrewFitnessSuitePhaseCompleted, 5)}
}

func admit(t *testing.T, moot *kubemootv1alpha1.Moot, req FormationRequest, objs ...client.Object) Decision {
	t.Helper()
	return AdmitFormation(context.Background(), mootFakeClient(t, objs...), moot, req)
}

func TestAdmitFormationRefusesAndAllowsEveryCase(t *testing.T) {
	deleting := poolMoot(nil)
	deleting.DeletionTimestamp = &metav1.Time{Time: time.Now()}
	deleting.Finalizers = []string{mootFinalizer}
	crews := func(n int, objs ...client.Object) []client.Object {
		out := append(baseObjects(), objs...)
		for i := 0; i < n; i++ {
			out = append(out, poolCrew("standing-"+string(rune('a'+i)), "", false))
		}
		return out
	}
	req := FormationRequest{Definition: poolDefinition, Agents: 2}
	tests := []struct {
		name   string
		moot   *kubemootv1alpha1.Moot
		req    FormationRequest
		objs   []client.Object
		reason string
		allow  bool
		defer_ bool
	}{
		{"no crews block is formation off", mootIn(poolNS), req, baseObjects(), ReasonFormationOff, false, false},
		{"formation disabled", poolMoot(func(c *kubemootv1alpha1.MootCrews) { c.Formation.Enabled = false }), req, baseObjects(), ReasonFormationOff, false, false},
		{"moot deleting", deleting, req, baseObjects(), ReasonMootDeleting, false, false},
		{"no definition named", poolMoot(nil), FormationRequest{Agents: 1}, baseObjects(), ReasonDefinitionMissing, false, false},
		{"definition not in the namespace", poolMoot(nil), FormationRequest{Definition: "ghost", Agents: 1}, baseObjects(), ReasonDefinitionMissing, false, false},
		{"definition with no suite has no baseline", poolMoot(nil), req, []client.Object{poolCrew(poolDefinition, "", false)}, ReasonNoBaseline, false, false},
		{"a running suite is no baseline", poolMoot(nil), req, []client.Object{poolCrew(poolDefinition, "", false), poolSuite(poolDefinition, kubemootv1alpha1.CrewFitnessSuitePhaseRunning, 2)}, ReasonNoBaseline, false, false},
		{"a failed suite is no baseline", poolMoot(nil), req, []client.Object{poolCrew(poolDefinition, "", false), poolSuite(poolDefinition, kubemootv1alpha1.CrewFitnessSuitePhaseFailed, 0)}, ReasonNoBaseline, false, false},
		{"a completed suite with no iteration is no baseline", poolMoot(nil), req, []client.Object{poolCrew(poolDefinition, "", false), poolSuite(poolDefinition, kubemootv1alpha1.CrewFitnessSuitePhaseCompleted, 0)}, ReasonNoBaseline, false, false},
		{"another crew's suite is no baseline", poolMoot(nil), req, []client.Object{poolCrew(poolDefinition, "", false), poolSuite("other", kubemootv1alpha1.CrewFitnessSuitePhaseCompleted, 3)}, ReasonNoBaseline, false, false},
		{"template missing", poolMoot(nil), FormationRequest{Definition: poolDefinition, Template: poolTemplate, Agents: 1}, baseObjects(), ReasonTemplateMissing, false, false},
		{"an agent that is not a template", poolMoot(nil), FormationRequest{Definition: poolDefinition, Template: "plain", Agents: 1},
			append(baseObjects(), &kubemootv1alpha1.Agent{ObjectMeta: metav1.ObjectMeta{Name: "plain", Namespace: poolNS}}), ReasonTemplateMissing, false, false},
		{"template relabeled out of the pool", poolMoot(nil), FormationRequest{Definition: poolDefinition, Template: poolTemplate, Agents: 1},
			append(baseObjects(), poolTemplateAgent(false)), ReasonTemplateNotInPool, false, false},
		{"template in the pool", poolMoot(nil), FormationRequest{Definition: poolDefinition, Template: poolTemplate, Agents: 1},
			append(baseObjects(), poolTemplateAgent(true)), ReasonAdmitted, true, false},
		{"empty selector matches every template", poolMoot(func(c *kubemootv1alpha1.MootCrews) { c.Pool.Templates = &metav1.LabelSelector{} }),
			FormationRequest{Definition: poolDefinition, Template: poolTemplate, Agents: 1}, append(baseObjects(), poolTemplateAgent(false)), ReasonAdmitted, true, false},
		{"over maxCrews with standing crews counted", poolMoot(func(c *kubemootv1alpha1.MootCrews) {
			c.Limits = &kubemootv1alpha1.MootLimits{MaxCrews: poolPtr(int32(3))}
		}),
			req, crews(2), ReasonOverMaxCrews, false, false},
		{"one under maxCrews", poolMoot(func(c *kubemootv1alpha1.MootCrews) {
			c.Limits = &kubemootv1alpha1.MootLimits{MaxCrews: poolPtr(int32(4))}
		}),
			req, crews(2), ReasonAdmitted, true, false},
		{"maxCrews 0 forms nothing", poolMoot(func(c *kubemootv1alpha1.MootCrews) {
			c.Limits = &kubemootv1alpha1.MootLimits{MaxCrews: poolPtr(int32(0))}
		}),
			req, baseObjects(), ReasonOverMaxCrews, false, false},
		{"over maxAgentsPerCrew", poolMoot(func(c *kubemootv1alpha1.MootCrews) {
			c.Limits = &kubemootv1alpha1.MootLimits{MaxAgentsPerCrew: poolPtr(int32(1))}
		}),
			req, baseObjects(), ReasonOverMaxAgents, false, false},
		{"over maxDepth by a parent chain", poolMoot(nil), FormationRequest{Definition: poolDefinition, Agents: 1, Parent: "child"},
			append(baseObjects(), poolCrew("root", "", true), poolCrew("child", "root", true)), ReasonOverMaxDepth, false, false},
		{"within maxDepth", poolMoot(nil), FormationRequest{Definition: poolDefinition, Agents: 1, Parent: "root"},
			append(baseObjects(), poolCrew("root", "", true)), ReasonAdmitted, true, false},
		{"a looping parent chain ends", poolMoot(nil), FormationRequest{Definition: poolDefinition, Agents: 1, Parent: "a"},
			append(baseObjects(), poolCrew("a", "b", true), poolCrew("b", "a", true)), ReasonOverMaxDepth, false, false},
		{"quota short of pods defers", poolMoot(nil), FormationRequest{Definition: poolDefinition, Agents: 2},
			append(baseObjects(), poolQuota(3, 3)), ReasonQuotaHeadroom, false, true},
		{"quota with room", poolMoot(nil), FormationRequest{Definition: poolDefinition, Agents: 2}, append(baseObjects(), poolQuota(5, 3)), ReasonAdmitted, true, false},
		{"no quota object", poolMoot(nil), req, baseObjects(), ReasonAdmitted, true, false},
		{"approval asker", poolMoot(func(c *kubemootv1alpha1.MootCrews) { c.Formation.Approval = kubemootv1alpha1.FormationApprovalAsker }),
			req, baseObjects(), ReasonNeedsApproval, true, false},
		{"approval admin", poolMoot(func(c *kubemootv1alpha1.MootCrews) { c.Formation.Approval = kubemootv1alpha1.FormationApprovalAdmin }),
			req, baseObjects(), ReasonNeedsApproval, true, false},
		{"approval unset is asker", poolMoot(func(c *kubemootv1alpha1.MootCrews) { c.Formation.Approval = "" }),
			req, baseObjects(), ReasonNeedsApproval, true, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := admit(t, tc.moot, tc.req, tc.objs...)
			if got.Reason != tc.reason || got.Allowed != tc.allow || got.Deferred != tc.defer_ {
				t.Fatalf("decision = %+v, want reason %s allowed %v deferred %v", got, tc.reason, tc.allow, tc.defer_)
			}
			if got.Message == "" {
				t.Error("a decision carries no message")
			}
			if got.NeedsApproval != (tc.reason == ReasonNeedsApproval) {
				t.Errorf("NeedsApproval = %v for %s", got.NeedsApproval, tc.reason)
			}
		})
	}
}

// A refusal names the definition and says no baseline exists.
func TestAdmitFormationNamesTheDefinitionWithNoBaseline(t *testing.T) {
	got := admit(t, poolMoot(nil), FormationRequest{Definition: poolDefinition, Agents: 1}, poolCrew(poolDefinition, "", false))
	if got.Reason != ReasonNoBaseline || !strings.Contains(got.Message, poolDefinition) || !strings.Contains(got.Message, "no fitness baseline") {
		t.Errorf("message = %q", got.Message)
	}
}

// A lowered limit never stops anything: the checks refuse a formation and create, patch or delete nothing.
func TestAdmitFormationChangesNothing(t *testing.T) {
	objs := append(baseObjects(), poolCrew("one", "", false), poolCrew("two", "", true))
	c := mootFakeClient(t, objs...)
	m := poolMoot(func(cr *kubemootv1alpha1.MootCrews) {
		cr.Limits = &kubemootv1alpha1.MootLimits{MaxCrews: poolPtr(int32(1))}
	})
	before := &kubemootv1alpha1.CrewList{}
	_ = c.List(context.Background(), before)
	got := AdmitFormation(context.Background(), c, m, FormationRequest{Definition: poolDefinition, Agents: 1})
	after := &kubemootv1alpha1.CrewList{}
	_ = c.List(context.Background(), after)
	if got.Reason != ReasonOverMaxCrews || len(before.Items) != len(after.Items) {
		t.Fatalf("decision %+v, crews %d -> %d", got, len(before.Items), len(after.Items))
	}
	for i := range after.Items {
		if after.Items[i].ResourceVersion != before.Items[i].ResourceVersion || !after.Items[i].DeletionTimestamp.IsZero() {
			t.Errorf("crew %s was touched", after.Items[i].Name)
		}
	}
}

func TestCrewDepthCountsTheParentChain(t *testing.T) {
	crews := []kubemootv1alpha1.Crew{*poolCrew("a", "", true), *poolCrew("b", "a", true), *poolCrew("c", "b", true), *poolCrew("s", "", false)}
	for name, want := range map[string]int32{"a": 1, "b": 2, "c": 3, "s": 1, "ghost": 0, "": 0} {
		if got := crewDepth(crews, name); got != want {
			t.Errorf("depth of %q = %d, want %d", name, got, want)
		}
	}
}

func TestPodsRemainingIsTheLeastAnyQuotaAllows(t *testing.T) {
	c := mootFakeClient(t, poolQuota(10, 4), &corev1.ResourceQuota{ObjectMeta: metav1.ObjectMeta{Name: "tight", Namespace: poolNS},
		Status: corev1.ResourceQuotaStatus{Hard: corev1.ResourceList{"pods": *resource.NewQuantity(3, resource.DecimalSI)}}},
		&corev1.ResourceQuota{ObjectMeta: metav1.ObjectMeta{Name: "memory-only", Namespace: poolNS},
			Status: corev1.ResourceQuotaStatus{Hard: corev1.ResourceList{"memory": resource.MustParse("1Gi")}}})
	left, covered, err := podsRemaining(context.Background(), c, poolNS)
	if err != nil || !covered || left != 3 {
		t.Fatalf("left %d covered %v err %v", left, covered, err)
	}
	if _, covered, _ := podsRemaining(context.Background(), c, "other"); covered {
		t.Error("a namespace with no quota reported coverage")
	}
	over := mootFakeClient(t, poolQuota(2, 5))
	if left, _, _ := podsRemaining(context.Background(), over, poolNS); left != 0 {
		t.Errorf("a quota used past its hard limit left %d, want 0", left)
	}
}

func TestPoolStatusCountsAndTheConditionNamesTheFigures(t *testing.T) {
	crews := []kubemootv1alpha1.Crew{*poolCrew("s1", "", false), *poolCrew("e1", "", true), *poolCrew("e2", "e1", true)}
	live := kubemootv1alpha1.Agent{ObjectMeta: metav1.ObjectMeta{Name: "live", Namespace: poolNS}}
	in, out := poolTemplateAgent(true), poolTemplateAgent(false)
	out.Name = "outside"
	policy := poolMoot(nil).EffectiveCrews()
	st := poolStatusOf(crews, []kubemootv1alpha1.Agent{live, *in, *out}, policy)
	want := kubemootv1alpha1.MootPoolStatus{Crews: 3, EphemeralCrews: 2, Agents: 1, Templates: 1, DeepestChain: 2}
	if *st != want {
		t.Fatalf("status = %+v, want %+v", *st, want)
	}
	m := poolMoot(func(c *kubemootv1alpha1.MootCrews) {
		c.Limits = &kubemootv1alpha1.MootLimits{MaxCrews: poolPtr(int32(2))}
	})
	setPoolCondition(m, st, m.EffectiveCrews())
	cond := mootConditionOf(m, kubemootv1alpha1.MootConditionPool)
	if cond.Status != metav1.ConditionFalse || cond.Reason != kubemootv1alpha1.MootReasonOverLimit || !strings.Contains(cond.Message, "3 crews, limit 2") {
		t.Errorf("condition = %+v", cond)
	}
	deep := poolMoot(func(c *kubemootv1alpha1.MootCrews) {
		c.Limits = &kubemootv1alpha1.MootLimits{MaxDepth: poolPtr(int32(1))}
	})
	setPoolCondition(deep, st, deep.EffectiveCrews())
	if cond := mootConditionOf(deep, kubemootv1alpha1.MootConditionPool); cond.Status != metav1.ConditionFalse {
		t.Errorf("a chain of 2 under maxDepth 1: %+v", cond)
	}
	setPoolCondition(m, st, poolMoot(nil).EffectiveCrews())
	if cond := mootConditionOf(m, kubemootv1alpha1.MootConditionPool); cond.Status != metav1.ConditionTrue || cond.Reason != kubemootv1alpha1.MootReasonWithinLimits {
		t.Errorf("within limits: %+v", cond)
	}
}

// A Moot from before the limits existed can hold more crews than the default maxCrews. With formation off the
// limits gate nothing, so the condition reports the counts and says so; it is no refusal.
func TestPoolConditionIsInformationalWhileFormationIsOff(t *testing.T) {
	st := &kubemootv1alpha1.MootPoolStatus{Crews: 12, DeepestChain: 4}
	m := mootIn(poolNS) // no spec.crews: formation off, maxCrews 8, maxDepth 2
	setPoolCondition(m, st, m.EffectiveCrews())
	cond := mootConditionOf(m, kubemootv1alpha1.MootConditionPool)
	if cond.Status != metav1.ConditionTrue || cond.Reason != kubemootv1alpha1.MootReasonFormationOff ||
		!strings.Contains(cond.Message, "12 crews, limit 8") || !strings.Contains(cond.Message, "formation is off") {
		t.Errorf("condition = %+v", cond)
	}
}

// Turning formation on makes the same counts a real refusal.
func TestPoolConditionIsOverLimitOnceFormationIsOn(t *testing.T) {
	st := &kubemootv1alpha1.MootPoolStatus{Crews: 12}
	m := poolMoot(nil)
	setPoolCondition(m, st, m.EffectiveCrews())
	cond := mootConditionOf(m, kubemootv1alpha1.MootConditionPool)
	if cond.Status != metav1.ConditionFalse || cond.Reason != kubemootv1alpha1.MootReasonOverLimit {
		t.Errorf("condition = %+v", cond)
	}
}

// A read that fails now is a state that can change: the formation is deferred, never refused for good.
func TestAReadThatFailsDefersTheFormationInsteadOfRefusingIt(t *testing.T) {
	failing := interceptor.Funcs{
		Get: func(context.Context, client.WithWatch, client.ObjectKey, client.Object, ...client.GetOption) error {
			return errors.New("apiserver unavailable")
		},
		List: func(context.Context, client.WithWatch, client.ObjectList, ...client.ListOption) error {
			return errors.New("apiserver unavailable")
		},
	}
	moot := poolMoot(nil)
	req := FormationRequest{Definition: poolDefinition, Template: poolTemplate, Agents: 1}
	for name, check := range map[string]formationCheck{
		"definition read": checkDefinitionExists,
		"baseline read":   checkDefinitionBaseline,
		"template read":   checkTemplateInPool,
		"crew list":       checkCrewCount,
		"quota read":      checkQuotaHeadroom,
	} {
		t.Run(name, func(t *testing.T) {
			v := &poolView{moot: moot, policy: moot.EffectiveCrews(), req: req,
				reader: fake.NewClientBuilder().WithScheme(scopeTestScheme(t)).WithInterceptorFuncs(failing).Build()}
			d := check(context.Background(), v)
			if d == nil || !d.Deferred || !strings.Contains(d.Message, "apiserver unavailable") {
				t.Fatalf("decision = %+v, want a deferred refusal naming the error", d)
			}
		})
	}
}

// A state that is settled stays a refusal: a missing definition does not come back by waiting.
func TestAMissingDefinitionIsStillARefusalNotADeferral(t *testing.T) {
	d := admit(t, poolMoot(nil), FormationRequest{Definition: "nothing", Agents: 1})
	if d.Allowed || d.Deferred || d.Reason != ReasonDefinitionMissing {
		t.Errorf("decision = %+v", d)
	}
}
