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

	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/internal/promptlayers"
)

const (
	envReviewConvene     = "KUBEMOOT_DISCUSS_REVIEW_CONVENE"
	envReviewFallback    = "KUBEMOOT_DISCUSS_REVIEW_FALLBACK"
	envReviewGeneralists = "KUBEMOOT_DISCUSS_REVIEW_GENERALISTS"
	envReviewOrder       = "KUBEMOOT_DISCUSS_REVIEW_ORDER"
	envReviewWhen        = "KUBEMOOT_DISCUSS_REVIEW_WHEN"
)

// +kubebuilder:rbac:groups=kubemoot.ai,resources=crewarchetypes,verbs=get;list;watch

// coordinatorReviewEnvVars tells the coordinator which analysts to convene for
// review, as its crew's CrewArchetype declares. Nothing is set when the archetype is
// missing or declares no review block, and the runtime then convenes every analyst.
func (r *AgentReconciler) coordinatorReviewEnvVars(ctx context.Context, agent *kubemootv1alpha1.Agent) []corev1.EnvVar {
	archetype := r.crewArchetype(ctx, agent)
	if archetype == nil {
		return nil
	}
	return reviewEnvVars(archetype.Spec.Review)
}

// crewArchetype is the CrewArchetype that coordinates the agent's crew, or nil when it is not
// installed: the one the agent's Crew names in spec.archetype, else the install's default (an
// agent with no Crew takes the default). The coordinator's review and ratify settings, the
// signals and the recheck all come from it.
func (r *AgentReconciler) crewArchetype(ctx context.Context, agent *kubemootv1alpha1.Agent) *kubemootv1alpha1.CrewArchetype {
	archetype, err := r.resolveCrewArchetype(ctx, agent)
	if err != nil {
		// The env builders return no error; assemblePolicyPrompts reads the same Moot and Crew in the same
		// reconcile and fails it on the same error, so the reconcile is requeued there.
		logf.FromContext(ctx).Error(err, "could not resolve the agent's CrewArchetype", "agent", agent.Name)
	}
	return archetype
}

// resolveCrewArchetype is crewArchetype with the error of a failed read returned.
func (r *AgentReconciler) resolveCrewArchetype(ctx context.Context, agent *kubemootv1alpha1.Agent) (*kubemootv1alpha1.CrewArchetype, error) {
	crew, err := crewOfAgent(ctx, r.Client, agent)
	if err != nil {
		return nil, err
	}
	archetype, _, err := crewArchetypeFor(ctx, r.Client, agent.Namespace, crew)
	return archetype, err
}

// enqueueAgentsOnArchetypeChange re-reconciles the agents of the crews that run on a
// CrewArchetype when it changes, so an edited block reaches the crews that use it: the coordinators read
// review, ratify and recheck, and every agent reads the declared signals. A
// CrewArchetype is cluster-scoped.
func enqueueAgentsOnArchetypeChange(cli client.Client) handler.EventHandler {
	return handler.EnqueueRequestsFromMapFunc(func(ctx context.Context, obj client.Object) []reconcile.Request {
		return mapArchetypeToAgents(ctx, cli, obj)
	})
}

// mapArchetypeToAgents is the mapping enqueueAgentsOnArchetypeChange applies; a non-archetype maps to none.
func mapArchetypeToAgents(ctx context.Context, cli client.Reader, obj client.Object) []reconcile.Request {
	if _, ok := obj.(*kubemootv1alpha1.CrewArchetype); !ok {
		return nil
	}
	agents := &kubemootv1alpha1.AgentList{}
	if err := cli.List(ctx, agents); err != nil {
		logf.FromContext(ctx).Error(err, "CrewArchetype propagation: list agents failed", "archetype", obj.GetName())
		return nil
	}
	return agentsOnArchetype(ctx, cli, agents.Items, string(promptlayers.LayerCrewArchetype), obj.GetName())
}

// agentRequests is a reconcile request for each of agents.
func agentRequests(agents []kubemootv1alpha1.Agent) []reconcile.Request {
	reqs := make([]reconcile.Request, 0, len(agents))
	for i := range agents {
		reqs = append(reqs, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(&agents[i])})
	}
	return reqs
}

// reviewEnvVars is the coordinator environment for an archetype's review block.
func reviewEnvVars(review *kubemootv1alpha1.ArchetypeReview) []corev1.EnvVar {
	if review == nil {
		return nil
	}
	var env []corev1.EnvVar
	if review.Convene != "" {
		env = append(env, corev1.EnvVar{Name: envReviewConvene, Value: string(review.Convene)})
	}
	if review.Fallback != "" {
		env = append(env, corev1.EnvVar{Name: envReviewFallback, Value: string(review.Fallback)})
	}
	if review.Generalists != "" {
		env = append(env, corev1.EnvVar{Name: envReviewGeneralists, Value: string(review.Generalists)})
	}
	if review.Order != "" {
		env = append(env, corev1.EnvVar{Name: envReviewOrder, Value: string(review.Order)})
	}
	if review.When != "" {
		env = append(env, corev1.EnvVar{Name: envReviewWhen, Value: string(review.When)})
	}
	return env
}
