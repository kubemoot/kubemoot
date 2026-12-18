/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

// csp_propagation.go wires CrewSchedulingPolicy changes to the agents they
// govern. Each agent's per-phase model binding (mulling / triage / synthesis)
// is derived during Agent reconcile from the crew's CrewSchedulingPolicy
// (agent_controller.findPolicyAndRule, through resolveSchedulingPolicy). Without a watch, editing a CSP rule —
// e.g. adding a `prefer` block to pin triage to latencyClass:low — would not
// take effect until the next Agent change or the (multi-hour) informer resync.
// This handler re-reconciles the crew's agents the moment the CSP changes.
package controller

import (
	"context"

	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// policySpecChanged passes a policy's creation and deletion and a change to its spec: the
// policy controller writes its status on every validation, which no crew or agent reads.
var policySpecChanged = predicate.GenerationChangedPredicate{}

// enqueueAgentsOnCSPChange returns an event handler that enqueues every Agent
// of the crews that name a changed CrewSchedulingPolicy in spec.schedulingPolicyRef (same
// namespace). CSP edits are rare, so listing per event is cheap.
func enqueueAgentsOnCSPChange(cli client.Client) handler.EventHandler {
	return handler.EnqueueRequestsFromMapFunc(func(ctx context.Context, obj client.Object) []reconcile.Request {
		return mapCSPToAgentRequests(ctx, cli, obj)
	})
}

// mapCSPToAgentRequests lists the Agents of the crews that name a CrewSchedulingPolicy
// and returns reconcile requests for them. Non-CSP objects map to none.
func mapCSPToAgentRequests(ctx context.Context, cli client.Client, obj client.Object) []reconcile.Request {
	csp, ok := obj.(*kubemootv1alpha1.CrewSchedulingPolicy)
	if !ok {
		return nil
	}
	log := logf.FromContext(ctx)
	crews := crewsNamingPolicy(ctx, cli, csp.Namespace, csp.Name)
	if len(crews) == 0 {
		return nil
	}
	agents := &kubemootv1alpha1.AgentList{}
	if err := cli.List(ctx, agents, client.InNamespace(csp.Namespace)); err != nil {
		log.Error(err, "CSP propagation: list agents failed", "csp", csp.Name)
		return nil
	}
	reqs := make([]reconcile.Request, 0, len(agents.Items))
	for i := range agents.Items {
		a := &agents.Items[i]
		if crews[a.Labels[labelCrew]] {
			reqs = append(reqs, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(a)})
		}
	}
	if len(reqs) > 0 {
		log.Info("CrewSchedulingPolicy changed; enqueueing agent reconciles",
			"csp", csp.Name, "crews", len(crews), "count", len(reqs))
	}
	return reqs
}

// crewsNamingPolicy is the set of Crew names in the namespace whose spec.schedulingPolicyRef
// is the policy, read through the field index. A failed read is logged and yields none.
func crewsNamingPolicy(ctx context.Context, cli client.Reader, namespace, policy string) map[string]bool {
	crews := &kubemootv1alpha1.CrewList{}
	if err := cli.List(ctx, crews, client.InNamespace(namespace),
		client.MatchingFields{crewSchedulingPolicyRefIndex: policy}); err != nil {
		logf.FromContext(ctx).Error(err, "CSP propagation: list crews failed", "csp", policy)
		return nil
	}
	out := make(map[string]bool, len(crews.Items))
	for i := range crews.Items {
		out[crews.Items[i].Name] = true
	}
	return out
}

// IndexCrewSchedulingPolicyRef registers the field index of Crews by spec.schedulingPolicyRef. The manager
// registers it once, before the controllers that read it.
func IndexCrewSchedulingPolicyRef(ctx context.Context, indexer client.FieldIndexer) error {
	return indexer.IndexField(ctx, &kubemootv1alpha1.Crew{}, crewSchedulingPolicyRefIndex, crewPolicyRefValue)
}

// crewPolicyRefValue is the index value of a Crew: the policy it names, none when it names none.
func crewPolicyRefValue(obj client.Object) []string {
	crew, ok := obj.(*kubemootv1alpha1.Crew)
	if !ok || crew.Spec.SchedulingPolicyRef == "" {
		return nil
	}
	return []string{crew.Spec.SchedulingPolicyRef}
}

// enqueueCrewsOnCSPChange enqueues the Crews that name a changed or removed CrewSchedulingPolicy,
// so their SchedulingPolicyResolved condition follows it.
func enqueueCrewsOnCSPChange(cli client.Reader) handler.EventHandler {
	return handler.EnqueueRequestsFromMapFunc(func(ctx context.Context, obj client.Object) []reconcile.Request {
		return mapCSPToCrewRequests(ctx, cli, obj)
	})
}

// mapCSPToCrewRequests is the mapping enqueueCrewsOnCSPChange applies; a non-policy maps to none.
func mapCSPToCrewRequests(ctx context.Context, cli client.Reader, obj client.Object) []reconcile.Request {
	if _, ok := obj.(*kubemootv1alpha1.CrewSchedulingPolicy); !ok {
		return nil
	}
	names := crewsNamingPolicy(ctx, cli, obj.GetNamespace(), obj.GetName())
	reqs := make([]reconcile.Request, 0, len(names))
	for n := range names {
		reqs = append(reqs, reconcile.Request{NamespacedName: types.NamespacedName{Namespace: obj.GetNamespace(), Name: n}})
	}
	return reqs
}
