/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package controller

import (
	"sort"
	"strings"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	aiv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// The capabilities a rule requires are the capability/<name> labels its hard constraints
// ask a Model to carry as "true". When no available model carries them all, the phase
// does not fail: every available model becomes a candidate, ranked by how many of the
// required capabilities it has. The runtime reads each candidate's unmet list and ranks
// by the same count; testdata/degraded-candidates.json holds the cases both sides read.

// requiredCapabilities is the sorted, distinct capability names the rule's Require and
// RequireExpressions ask for as "true".
func requiredCapabilities(rule *aiv1alpha1.SchedulingRule) []string {
	if rule == nil {
		return nil
	}
	set := map[string]bool{}
	if rule.Require != nil {
		for k, v := range rule.Require.MatchLabels {
			addCapability(set, k, v == valueTrue)
		}
		for _, e := range rule.Require.MatchExpressions {
			addCapability(set, e.Key, selectorWantsTrue(e))
		}
	}
	for _, e := range rule.RequireExpressions {
		addCapability(set, e.Key, expressionWantsTrue(e))
	}
	out := make([]string, 0, len(set))
	for name := range set {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// addCapability records key as a required capability when it is a capability label that
// the constraint wants set to true.
func addCapability(set map[string]bool, key string, wantsTrue bool) {
	if name, ok := strings.CutPrefix(key, aiv1alpha1.CapabilityLabelPrefix); ok && name != "" && wantsTrue {
		set[name] = true
	}
}

// isCapabilityKey reports whether a label key names a capability (capability/<name>).
func isCapabilityKey(key string) bool {
	return strings.HasPrefix(key, aiv1alpha1.CapabilityLabelPrefix)
}

// hasCapability reports whether a Model's labels carry the capability as "true". It is the one
// test of "has this capability": the ability score and the unmet list both read it.
func hasCapability(lbls map[string]string, name string) bool {
	return lbls[aiv1alpha1.CapabilityLabelPrefix+name] == valueTrue
}

func selectorWantsTrue(e metav1.LabelSelectorRequirement) bool {
	return e.Operator == metav1.LabelSelectorOpExists || (e.Operator == metav1.LabelSelectorOpIn && hasTrue(e.Values))
}

func expressionWantsTrue(e corev1.NodeSelectorRequirement) bool {
	return e.Operator == corev1.NodeSelectorOpExists || (e.Operator == corev1.NodeSelectorOpIn && hasTrue(e.Values))
}

func hasTrue(values []string) bool {
	for _, v := range values {
		if v == valueTrue {
			return true
		}
	}
	return false
}

// unmetCapabilities is the required capabilities a Model's labels do not carry as "true".
func unmetCapabilities(required []string, lbls map[string]string) []string {
	var out []string
	for _, c := range required {
		if !hasCapability(lbls, c) {
			out = append(out, c)
		}
	}
	return out
}

// relaxedRule is the rule with its capability constraints waived: what applies when no
// available model meets them. Every other hard constraint (a size, a context window) and
// the preferences stay, since those limit what a model can do rather than what it offers.
func relaxedRule(rule *aiv1alpha1.SchedulingRule) *aiv1alpha1.SchedulingRule {
	if rule == nil {
		return nil
	}
	relaxed := *rule
	relaxed.Require = withoutCapabilitySelector(rule.Require)
	relaxed.RequireExpressions = nil
	for _, e := range rule.RequireExpressions {
		if !isCapabilityKey(e.Key) {
			relaxed.RequireExpressions = append(relaxed.RequireExpressions, e)
		}
	}
	return &relaxed
}

// withoutCapabilitySelector is the selector without its capability labels; nil when
// nothing else is left.
func withoutCapabilitySelector(sel *metav1.LabelSelector) *metav1.LabelSelector {
	if sel == nil {
		return nil
	}
	out := &metav1.LabelSelector{}
	for k, v := range sel.MatchLabels {
		if !isCapabilityKey(k) {
			if out.MatchLabels == nil {
				out.MatchLabels = map[string]string{}
			}
			out.MatchLabels[k] = v
		}
	}
	for _, e := range sel.MatchExpressions {
		if !isCapabilityKey(e.Key) {
			out.MatchExpressions = append(out.MatchExpressions, e)
		}
	}
	if len(out.MatchLabels) == 0 && len(out.MatchExpressions) == 0 {
		return nil
	}
	return out
}

// degradable reports whether the rule requires any capability, so that it can degrade.
func degradable(rule *aiv1alpha1.SchedulingRule) bool {
	return len(requiredCapabilities(rule)) > 0
}

// fewerUnmet orders two unmet lists: fewer missing capabilities first.
func fewerUnmet(a, b []string) (before, decided bool) {
	if len(a) == len(b) {
		return false, false
	}
	return len(a) < len(b), true
}
