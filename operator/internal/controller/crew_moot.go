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
	"slices"
	"strings"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

const (
	// conditionTypeMoot says which door serves the crew: the namespace's Moot, or, with no Moot,
	// built-in defaults. It is informational and never affects Ready.
	conditionTypeMoot = "Moot"
	// reasonInMoot: the namespace's Moot serves the crew and sets who may ask.
	reasonInMoot = "InMoot"
	// reasonMootDefaulted: the namespace has no Moot, so the crew runs its own door on the
	// built-in defaults.
	reasonMootDefaulted = "Defaulted"
	// reasonDiscussionDisabled: the crew is not served at a door.
	reasonDiscussionDisabled = "DiscussionDisabled"

	// conditionTypeRestriction says whether the crew's restrictTo narrows who may ask it.
	conditionTypeRestriction = "Restriction"
	// reasonNarrows: the crew asks a subset of the Moot's askers.
	reasonNarrows = "Narrows"
	// reasonNoMoot: restrictTo is set and nothing here applies it, because the namespace has no Moot.
	reasonNoMoot = "NoMoot"
	// reasonOutsideMoot: restrictTo names a group or account the Moot's rule never admits, so
	// the name admits no one. A crew can only narrow: nobody the Moot refuses is ever admitted.
	reasonOutsideMoot = "OutsideMoot"
)

// reconcileMootCondition records which door serves the crew.
func reconcileMootCondition(crew *kubemootv1alpha1.Crew, moot *kubemootv1alpha1.Moot) {
	switch {
	case crew.Spec.Discussion != nil && !crew.Spec.Discussion.IsEnabled():
		setCrewCondition(crew, conditionTypeMoot, metav1.ConditionFalse, reasonDiscussionDisabled,
			"spec.discussion.enabled is false: no door serves this crew.")
	case moot == nil:
		setCrewCondition(crew, conditionTypeMoot, metav1.ConditionFalse, reasonMootDefaulted,
			"The namespace has no Moot, so the crew's own door runs on the built-in defaults (identity required, Kubernetes "+
				"tokens checked). Create a Moot named "+kubemootv1alpha1.MootName+" in the namespace to set who may ask.")
	default:
		setCrewCondition(crew, conditionTypeMoot, metav1.ConditionTrue, reasonInMoot,
			"The namespace's Moot serves this crew at its door and sets who may ask.")
	}
}

// reconcileRestriction records the Restriction condition of a crew that declares restrictTo, and
// removes it from one that does not. A restriction is applied by the Moot's door as a second rule
// after the Moot's own, so it can only narrow. The condition says so, and says when a name in it
// can never admit anyone because the Moot's rule does not.
func reconcileRestriction(crew *kubemootv1alpha1.Crew, moot *kubemootv1alpha1.Moot) {
	if crew.Spec.Discussion == nil || crew.Spec.Discussion.RestrictTo == nil {
		meta.RemoveStatusCondition(&crew.Status.Conditions, conditionTypeRestriction)
		return
	}
	rule := crew.Spec.Discussion.RestrictTo
	if moot == nil {
		setCrewCondition(crew, conditionTypeRestriction, metav1.ConditionFalse, reasonNoMoot,
			"spec.discussion.restrictTo narrows who the Moot's door admits, and the namespace has no Moot, so it applies nothing.")
		return
	}
	if outside := namesOutsideMoot(rule, moot); len(outside) > 0 {
		setCrewCondition(crew, conditionTypeRestriction, metav1.ConditionFalse, reasonOutsideMoot, fmt.Sprintf(
			"restrictTo names %s, which the Moot's rule never admits, so no one is admitted by it. "+
				"A crew narrows who may ask and never widens it.", strings.Join(outside, ", ")))
		return
	}
	setCrewCondition(crew, conditionTypeRestriction, metav1.ConditionTrue, reasonNarrows,
		"Only the people the Moot admits who also pass restrictTo may ask this crew.")
}

// namesOutsideMoot are the names in the crew's restriction that the Moot's rule cannot admit: a
// group when the Moot's rule is issuerGroups and lacks it, or an account the Moot does not declare.
func namesOutsideMoot(rule *kubemootv1alpha1.AskerRule, moot *kubemootv1alpha1.Moot) []string {
	access := discussionAccess(moot)
	var outside []string
	if askers := access.Askers; askers != nil && len(askers.IssuerGroups) > 0 {
		for _, g := range rule.IssuerGroups {
			if !slices.Contains(askers.IssuerGroups, g) {
				outside = append(outside, fmt.Sprintf("group %q", g))
			}
		}
	}
	if account := rule.ConnectedAccount; account != "" && !slices.ContainsFunc(mootAccounts(moot), func(a kubemootv1alpha1.ConnectedAccount) bool {
		return a.Name == account
	}) {
		outside = append(outside, fmt.Sprintf("account %q", account))
	}
	return outside
}
