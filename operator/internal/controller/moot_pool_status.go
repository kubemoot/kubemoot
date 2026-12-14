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
	"fmt"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// reportPool sets status.pool and the Pool condition from the namespace's crews, agents and quota. It only
// reports: a Moot over a limit is a working Moot that cannot grow, and nothing here deletes, scales or
// patches a Crew or an Agent.
func (r *MootReconciler) reportPool(ctx context.Context, moot *kubemootv1alpha1.Moot) error {
	ns := moot.Status.Namespace
	policy := moot.EffectiveCrews()
	crews, err := liveCrews(ctx, r, ns)
	if err != nil {
		return err
	}
	agents := &kubemootv1alpha1.AgentList{}
	if err := r.List(ctx, agents, client.InNamespace(ns)); err != nil {
		return err
	}
	remaining, covered, err := podsRemaining(ctx, r, ns)
	if err != nil {
		return err
	}
	st := poolStatusOf(crews, agents.Items, policy)
	if covered {
		st.PodsRemaining = &remaining
	}
	moot.Status.Pool = st
	setPoolCondition(moot, st, policy)
	return nil
}

// poolStatusOf counts the crews, the agents that are not templates, the templates the pool selects and the
// deepest chain of ephemeral crews.
func poolStatusOf(crews []kubemootv1alpha1.Crew, agents []kubemootv1alpha1.Agent, p kubemootv1alpha1.EffectiveCrewsPolicy) *kubemootv1alpha1.MootPoolStatus {
	st := &kubemootv1alpha1.MootPoolStatus{Crews: int32(len(crews))}
	for i := range crews {
		if !crews[i].IsEphemeral() {
			continue
		}
		st.EphemeralCrews++
		st.DeepestChain = max(st.DeepestChain, crewDepth(crews, crews[i].Name))
	}
	for i := range agents {
		switch {
		case !isTemplate(&agents[i]):
			st.Agents++
		case templateSelected(p.Templates, &agents[i]):
			st.Templates++
		}
	}
	return st
}

// setPoolCondition is True while the namespace is within its limits and, while formation is on, False with the
// figures when it holds more crews than maxCrews or a deeper chain than maxDepth. With formation off it is True
// with the counts alone.
func setPoolCondition(moot *kubemootv1alpha1.Moot, st *kubemootv1alpha1.MootPoolStatus, p kubemootv1alpha1.EffectiveCrewsPolicy) {
	switch {
	case !p.FormationEnabled:
		// The limits gate the formation of crews. With formation off nothing is refused, so a Moot that holds
		// more crews than the default limit (a Moot from before the limits existed) is not "over" anything.
		setMootCondition(moot, kubemootv1alpha1.MootConditionPool, metav1.ConditionTrue, kubemootv1alpha1.MootReasonFormationOff,
			fmt.Sprintf("%d crews, limit %d; formation is off, so the limits gate nothing", st.Crews, p.MaxCrews))
	case st.Crews > p.MaxCrews:
		setMootCondition(moot, kubemootv1alpha1.MootConditionPool, metav1.ConditionFalse, kubemootv1alpha1.MootReasonOverLimit,
			fmt.Sprintf("%d crews, limit %d: no crew is formed until the count is under the limit; nothing is stopped", st.Crews, p.MaxCrews))
	case st.DeepestChain > p.MaxDepth:
		setMootCondition(moot, kubemootv1alpha1.MootConditionPool, metav1.ConditionFalse, kubemootv1alpha1.MootReasonOverLimit,
			fmt.Sprintf("a chain of %d crews, limit %d: no crew is formed until the chain is under the limit; nothing is stopped", st.DeepestChain, p.MaxDepth))
	default:
		setMootCondition(moot, kubemootv1alpha1.MootConditionPool, metav1.ConditionTrue, kubemootv1alpha1.MootReasonWithinLimits,
			fmt.Sprintf("%d crews, limit %d", st.Crews, p.MaxCrews))
	}
}
