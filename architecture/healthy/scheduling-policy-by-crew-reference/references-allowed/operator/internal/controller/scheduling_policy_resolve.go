/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

// scheduling_policy_resolve.go is the one place that decides which scheduling policy a crew
// runs on. A Crew names its policy (spec.schedulingPolicyRef); a policy names no crew. The
// scheduler, the fitness realm, the Crew's SchedulingPolicyResolved condition and the policy
// controller all read the answer from resolveSchedulingPolicy, never by matching policies
// to crews themselves.
package controller

import (
	"context"
	"fmt"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// The reasons of the SchedulingPolicyResolved condition, in the order resolution tries them.
const (
	reasonSchedulingNamedPolicy      = "NamedPolicy"
	reasonSchedulingArchetypeDefault = "ArchetypeDefault"
	reasonSchedulingInstallDefault   = "InstallDefault"
	reasonSchedulingPolicyNotFound   = "PolicyNotFound"
)

// crewSchedulingPolicyRefIndex is the field index of Crews by spec.schedulingPolicyRef.
const crewSchedulingPolicyRefIndex = "spec.schedulingPolicyRef"

// resolvedScheduling is the scheduling policy a crew runs on and why.
type resolvedScheduling struct {
	// Policy is the policy that applies. For the archetype default it is built from the
	// archetype's scheduling block (named for the archetype, in no namespace). Nil for the
	// install default: no per-phase rules, the realm's placement policy.
	Policy *kubemootv1alpha1.CrewSchedulingPolicy
	// Reason is the condition reason: NamedPolicy, ArchetypeDefault, InstallDefault or, when the
	// named policy is missing, PolicyNotFound (and Policy then holds the fallback that applies).
	Reason  string
	Message string
}

// Condition is the SchedulingPolicyResolved condition for the resolution.
func (r resolvedScheduling) Condition() metav1.Condition {
	status := metav1.ConditionTrue
	if r.Reason == reasonSchedulingPolicyNotFound {
		status = metav1.ConditionFalse
	}
	return metav1.Condition{Type: kubemootv1alpha1.ConditionSchedulingPolicyResolved, Status: status, Reason: r.Reason, Message: r.Message}
}

// pickSchedulingPolicy is the resolution itself, on what has been read: the named policy (nil
// when the crew names none or it does not exist; named says which), else the archetype's
// scheduling block, else the install default.
func pickSchedulingPolicy(named *kubemootv1alpha1.CrewSchedulingPolicy, refName string, arch *kubemootv1alpha1.CrewArchetype) resolvedScheduling {
	if named != nil {
		return resolvedScheduling{Policy: named, Reason: reasonSchedulingNamedPolicy,
			Message: fmt.Sprintf("CrewSchedulingPolicy %q applies", named.Name)}
	}
	fallback := archetypeOrInstallDefault(arch)
	if refName != "" {
		fallback.Reason = reasonSchedulingPolicyNotFound
		fallback.Message = fmt.Sprintf("CrewSchedulingPolicy %q is not in the crew's namespace; %s", refName, fallback.Message)
	}
	return fallback
}

// archetypeOrInstallDefault is the archetype's scheduling block as a policy, else the install default.
func archetypeOrInstallDefault(arch *kubemootv1alpha1.CrewArchetype) resolvedScheduling {
	if arch != nil && arch.Spec.Scheduling != nil {
		return resolvedScheduling{
			Policy: &kubemootv1alpha1.CrewSchedulingPolicy{
				ObjectMeta: metav1.ObjectMeta{Name: arch.Name},
				Spec:       *arch.Spec.Scheduling.DeepCopy(),
			},
			Reason:  reasonSchedulingArchetypeDefault,
			Message: fmt.Sprintf("CrewArchetype %q carries a default scheduling policy, which applies", arch.Name),
		}
	}
	return resolvedScheduling{Reason: reasonSchedulingInstallDefault,
		Message: "no policy is named and the archetype carries none, so the install default applies: no per-phase rules, the realm's placement policy"}
}

// resolveSchedulingPolicy reads what resolution needs and applies it for the crew. A nil crew
// (an agent with none) resolves to the archetype default of the namespace's Moot, else the
// install default. A failed read is returned; a missing policy or archetype is not an error.
func resolveSchedulingPolicy(ctx context.Context, c client.Reader, namespace string, crew *kubemootv1alpha1.Crew) (resolvedScheduling, error) {
	var named *kubemootv1alpha1.CrewSchedulingPolicy
	refName := ""
	if crew != nil {
		refName = crew.Spec.SchedulingPolicyRef
	}
	if refName != "" {
		found := &kubemootv1alpha1.CrewSchedulingPolicy{}
		err := c.Get(ctx, types.NamespacedName{Namespace: namespace, Name: refName}, found)
		switch {
		case err == nil:
			named = found
		case !apierrors.IsNotFound(err):
			return resolvedScheduling{}, fmt.Errorf("reading CrewSchedulingPolicy %s: %w", refName, err)
		}
	}
	if named != nil {
		return pickSchedulingPolicy(named, refName, nil), nil
	}
	arch, _, err := crewArchetypeFor(ctx, c, namespace, crew)
	if err != nil {
		return resolvedScheduling{}, err
	}
	return pickSchedulingPolicy(nil, refName, arch), nil
}

// resolveAgentScheduling is resolveSchedulingPolicy for the crew an Agent belongs to.
func resolveAgentScheduling(ctx context.Context, c client.Reader, agent *kubemootv1alpha1.Agent) (resolvedScheduling, error) {
	crew, err := crewOfAgent(ctx, c, agent)
	if err != nil {
		return resolvedScheduling{}, err
	}
	return resolveSchedulingPolicy(ctx, c, agent.Namespace, crew)
}
