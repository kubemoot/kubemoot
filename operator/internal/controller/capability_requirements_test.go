/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package controller

import (
	"encoding/json"
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	aiv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

const (
	notASize       = "enormous"
	capToolCalling = "tool-calling"
	capReasoning   = "reasoning"
	capVision      = "vision"
	capCodeRun     = "code-run"
	capPrefix      = aiv1alpha1.CapabilityLabelPrefix
	capScoreLabel  = "fixture/score"
)

type fixtureModel struct {
	Name      string   `json:"name"`
	Abilities []string `json:"abilities"`
	Size      string   `json:"size"`
	Score     int      `json:"score"`
}

type fixtureCandidate struct {
	Model string   `json:"model"`
	Score int64    `json:"score"`
	Unmet []string `json:"unmet"`
}

type degradedFixture struct {
	Cases []struct {
		Name      string             `json:"name"`
		Required  []string           `json:"required"`
		Models    []fixtureModel     `json:"models"`
		Published []fixtureCandidate `json:"published"`
		Tier      []string           `json:"tier"`
	} `json:"cases"`
	Descriptions []struct {
		Unmet []string `json:"unmet"`
		Text  string   `json:"text"`
	} `json:"descriptions"`
}

// ruleRequiring is a rule that requires the capabilities and prefers by the fixture's score label.
func ruleRequiring(required []string, scores map[int]bool) *aiv1alpha1.SchedulingRule {
	rule := &aiv1alpha1.SchedulingRule{Phase: phaseMulling}
	if len(required) > 0 {
		rule.Require = &metav1.LabelSelector{MatchLabels: map[string]string{}}
		for _, c := range required {
			if class, isSize := strings.CutPrefix(c, sizeRequirementPrefix); isSize {
				rule.Require.MatchExpressions = append(rule.Require.MatchExpressions, metav1.LabelSelectorRequirement{
					Key: aiv1alpha1.LabelSize, Operator: metav1.LabelSelectorOpIn, Values: sizesFrom(class)})
				continue
			}
			rule.Require.MatchLabels[capPrefix+c] = valueTrue
		}
	}
	for s := range scores {
		rule.Prefer = append(rule.Prefer, aiv1alpha1.PreferenceTerm{Weight: int32(s),
			Selector: &metav1.LabelSelector{MatchLabels: map[string]string{capScoreLabel: strconv.Itoa(s)}}})
	}
	return rule
}

// The candidates the operator publishes for each shared case are the ones the runtime's tests read.
func TestPublishedCandidatesMatchTheSharedFixture(t *testing.T) {
	raw, err := os.ReadFile("../../../testdata/degraded-candidates.json")
	if err != nil {
		t.Fatal(err)
	}
	var fx degradedFixture
	if err := json.Unmarshal(raw, &fx); err != nil || len(fx.Cases) == 0 {
		t.Fatalf("fixture: %v (%d cases)", err, len(fx.Cases))
	}
	for _, c := range fx.Cases {
		rule, models := fixtureRuleAndModels(c.Required, c.Models)
		got := rankedCandidates("", rule, models, phaseScoring{Required: requiredCapabilities(rule)})
		wantPublished(t, c.Name, got, c.Published)
	}
}

// fixtureRuleAndModels builds a rule that requires the capabilities and prefers by the
// fixture's score label, and the Models the case lists.
func fixtureRuleAndModels(required []string, cases []fixtureModel) (*aiv1alpha1.SchedulingRule, []aiv1alpha1.Model) {
	scores := map[int]bool{}
	models := make([]aiv1alpha1.Model, 0, len(cases))
	for _, m := range cases {
		lbls := map[string]string{}
		for _, a := range m.Abilities {
			lbls[capPrefix+a] = valueTrue
		}
		if m.Size != "" {
			lbls[aiv1alpha1.LabelSize] = m.Size
		}
		if m.Score > 0 {
			lbls[capScoreLabel] = strconv.Itoa(m.Score)
			scores[m.Score] = true
		}
		models = append(models, candModel(m.Name, m.Name, true, lbls))
	}
	return ruleRequiring(required, scores), models
}

// wantPublished fails unless got is the published list of the case, in order.
func wantPublished(t *testing.T, name string, got []modelCandidate, want []fixtureCandidate) {
	t.Helper()
	if len(got) != len(want) {
		t.Errorf("%s: got %+v, want %d candidates", name, got, len(want))
		return
	}
	for i, w := range want {
		if got[i].Model != w.Model || got[i].Score != w.Score || !sameList(got[i].Unmet, w.Unmet) {
			t.Errorf("%s: candidate %d = %+v, want %+v", name, i, got[i], w)
		}
	}
}

// sizesFrom is the size classes of at least class.
func sizesFrom(class string) []string {
	var out []string
	for _, s := range []string{aiv1alpha1.SizeSmall, aiv1alpha1.SizeMedium, aiv1alpha1.SizeLarge} {
		if sizeRank(s) >= sizeRank(class) {
			out = append(out, s)
		}
	}
	return out
}

func sameList(a, b []string) bool {
	return len(a) == len(b) && (len(a) == 0 || reflect.DeepEqual(a, b))
}

func TestRequiredCapabilitiesReadsEveryWayARuleAsksForOne(t *testing.T) {
	rule := &aiv1alpha1.SchedulingRule{
		Require: &metav1.LabelSelector{
			MatchLabels: map[string]string{capPrefix + capToolCalling: valueTrue, aiv1alpha1.LabelSize: aiv1alpha1.SizeLarge, capPrefix + capVision: valueFalse},
			MatchExpressions: []metav1.LabelSelectorRequirement{
				{Key: capPrefix + capReasoning, Operator: metav1.LabelSelectorOpExists}},
		},
		RequireExpressions: []corev1.NodeSelectorRequirement{
			{Key: capPrefix + capCodeRun, Operator: corev1.NodeSelectorOpIn, Values: []string{valueTrue}},
			{Key: aiv1alpha1.LabelContextTokens, Operator: corev1.NodeSelectorOpGt, Values: []string{"16383"}}},
	}
	want := []string{capCodeRun, capReasoning, unmetLargeSize, capToolCalling}
	if got := requiredCapabilities(rule); !reflect.DeepEqual(got, want) {
		t.Errorf("required = %v, want %v", got, want)
	}
	if got := requiredCapabilities(nil); len(got) != 0 {
		t.Errorf("a nil rule requires nothing: %v", got)
	}
	if got := requiredCapabilities(&aiv1alpha1.SchedulingRule{}); len(got) != 0 {
		t.Errorf("an empty rule requires nothing: %v", got)
	}
}

func TestRelaxedRuleWaivesCapabilitiesAndKeepsTheContextWindow(t *testing.T) {
	rule := &aiv1alpha1.SchedulingRule{
		Require: &metav1.LabelSelector{MatchLabels: map[string]string{capPrefix + capToolCalling: valueTrue, aiv1alpha1.LabelSize: aiv1alpha1.SizeLarge}},
		RequireExpressions: []corev1.NodeSelectorRequirement{
			{Key: capPrefix + capReasoning, Operator: corev1.NodeSelectorOpExists},
			{Key: aiv1alpha1.LabelContextTokens, Operator: corev1.NodeSelectorOpGt, Values: []string{"16383"}}},
	}
	relaxed := relaxedRule(rule)
	if len(requiredCapabilities(relaxed)) != 0 {
		t.Errorf("capabilities are waived: %v", requiredCapabilities(relaxed))
	}
	if relaxed.Require != nil || len(relaxed.RequireExpressions) != 1 {
		t.Errorf("only the context window stays hard: %+v", relaxed)
	}
	if len(requiredCapabilities(rule)) != 3 {
		t.Error("the original rule is not changed")
	}
	if relaxedRule(nil) != nil {
		t.Error("a nil rule stays nil")
	}
}

func TestUnmetCapabilitiesNamesWhatTheModelLacks(t *testing.T) {
	lbls := map[string]string{capPrefix + capToolCalling: valueTrue, capPrefix + capReasoning: valueFalse}
	got := unmetCapabilities([]string{capReasoning, capToolCalling, capVision}, lbls)
	if !reflect.DeepEqual(got, []string{capReasoning, capVision}) {
		t.Errorf("unmet = %v", got)
	}
	if got := unmetCapabilities(nil, lbls); len(got) != 0 {
		t.Errorf("nothing required, nothing unmet: %v", got)
	}
}

func TestUnmetRequirementsAreWordedAsTheSharedFixtureSays(t *testing.T) {
	raw, err := os.ReadFile("../../../testdata/degraded-candidates.json")
	if err != nil {
		t.Fatal(err)
	}
	var fx degradedFixture
	if err := json.Unmarshal(raw, &fx); err != nil || len(fx.Descriptions) == 0 {
		t.Fatalf("fixture: %v (%d descriptions)", err, len(fx.Descriptions))
	}
	for _, d := range fx.Descriptions {
		if got := strings.Join(describeUnmet(d.Unmet), ", "); got != d.Text {
			t.Errorf("describeUnmet(%v) = %q, want %q", d.Unmet, got, d.Text)
		}
	}
}

func TestARequiredSizeIsTheSmallestClassTheRuleAllows(t *testing.T) {
	cases := map[string]*aiv1alpha1.SchedulingRule{
		unmetLargeSize: {Require: &metav1.LabelSelector{MatchLabels: map[string]string{aiv1alpha1.LabelSize: aiv1alpha1.SizeLarge}}},
		"size:medium": {Require: &metav1.LabelSelector{MatchExpressions: []metav1.LabelSelectorRequirement{
			{Key: aiv1alpha1.LabelSize, Operator: metav1.LabelSelectorOpIn, Values: []string{aiv1alpha1.SizeLarge, aiv1alpha1.SizeMedium}}}}},
		"size:small": {RequireExpressions: []corev1.NodeSelectorRequirement{
			{Key: aiv1alpha1.LabelSize, Operator: corev1.NodeSelectorOpIn, Values: []string{aiv1alpha1.SizeSmall, notASize}}}},
	}
	for want, rule := range cases {
		if got := requiredCapabilities(rule); len(got) != 1 || got[0] != want {
			t.Errorf("required = %v, want [%s]", got, want)
		}
	}
	bogus := &aiv1alpha1.SchedulingRule{Require: &metav1.LabelSelector{MatchLabels: map[string]string{aiv1alpha1.LabelSize: notASize}}}
	if got := requiredCapabilities(bogus); len(got) != 0 {
		t.Errorf("an unknown size class requires nothing: %v", got)
	}
	context := &aiv1alpha1.SchedulingRule{RequireExpressions: []corev1.NodeSelectorRequirement{
		{Key: aiv1alpha1.LabelContextTokens, Operator: corev1.NodeSelectorOpGt, Values: []string{"16383"}}}}
	if got := requiredCapabilities(context); len(got) != 0 {
		t.Errorf("a context window is never degraded: %v", got)
	}
}

func TestRelaxedRuleWaivesTheSizeAndKeepsTheContextWindow(t *testing.T) {
	rule := &aiv1alpha1.SchedulingRule{
		Require: &metav1.LabelSelector{MatchLabels: map[string]string{aiv1alpha1.LabelSize: aiv1alpha1.SizeLarge}},
		RequireExpressions: []corev1.NodeSelectorRequirement{
			{Key: aiv1alpha1.LabelContextTokens, Operator: corev1.NodeSelectorOpGt, Values: []string{"16383"}}},
	}
	relaxed := relaxedRule(rule)
	if relaxed.Require != nil || len(relaxed.RequireExpressions) != 1 {
		t.Errorf("relaxed = %+v", relaxed)
	}
}
