/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

// archetype_propagation.go maps a change to an archetype, or to what picks one, to the resources whose
// status or pods depend on it: the Crews and Moots that run on the archetype, the CrewSchedulingPolicies
// validated against it, and the Agents whose prompt holds its files.
package controller

import (
	"context"

	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/internal/promptlayers"
)

// enqueueCrewsOnCrewArchetypeChange enqueues the Crews that run on a changed, added or removed CrewArchetype:
// those that name it, and those that name none or a refused one and so take it as their Moot's default.
func enqueueCrewsOnCrewArchetypeChange(cli client.Reader) handler.EventHandler {
	return handler.EnqueueRequestsFromMapFunc(func(ctx context.Context, obj client.Object) []reconcile.Request {
		return crewsOnCrewArchetype(ctx, cli, obj)
	})
}

// crewsOnCrewArchetype is the mapping enqueueCrewsOnCrewArchetypeChange applies.
func crewsOnCrewArchetype(ctx context.Context, cli client.Reader, obj client.Object) []reconcile.Request {
	crews := &kubemootv1alpha1.CrewList{}
	if err := cli.List(ctx, crews); err != nil {
		logf.FromContext(ctx).Error(err, "CrewArchetype propagation: list crews failed", "archetype", obj.GetName())
		return nil
	}
	var reqs []reconcile.Request
	for i := range crews.Items {
		crew := &crews.Items[i]
		moot, err := mootOf(ctx, cli, crew.Namespace)
		if err != nil {
			logf.FromContext(ctx).Error(err, "CrewArchetype propagation: read the Moot failed", "namespace", crew.Namespace)
			continue
		}
		if chooseCrewArchetype(crew, moot).Name == obj.GetName() {
			reqs = append(reqs, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(crew)})
		}
	}
	return reqs
}

// enqueueMootsOnMootArchetypeChange enqueues the Moots that run on a changed, added or removed MootArchetype:
// those that name it and those that name none and take the install's default.
func enqueueMootsOnMootArchetypeChange(cli client.Reader) handler.EventHandler {
	return handler.EnqueueRequestsFromMapFunc(func(ctx context.Context, obj client.Object) []reconcile.Request {
		return mootsOnMootArchetype(ctx, cli, obj)
	})
}

// mootsOnMootArchetype is the mapping enqueueMootsOnMootArchetypeChange applies.
func mootsOnMootArchetype(ctx context.Context, cli client.Reader, obj client.Object) []reconcile.Request {
	moots := &kubemootv1alpha1.MootList{}
	if err := cli.List(ctx, moots); err != nil {
		logf.FromContext(ctx).Error(err, "MootArchetype propagation: list Moots failed", "archetype", obj.GetName())
		return nil
	}
	var reqs []reconcile.Request
	for i := range moots.Items {
		if chooseMootArchetype(&moots.Items[i]).Name == obj.GetName() {
			reqs = append(reqs, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(&moots.Items[i])})
		}
	}
	return reqs
}

// enqueuePoliciesOnCrewChange enqueues the CrewSchedulingPolicies that apply to a Crew: those that name it in
// crewRef, and those with an empty crewRef, which are validated against the namespace's resolution.
func enqueuePoliciesOnCrewChange(cli client.Reader) handler.EventHandler {
	return handler.EnqueueRequestsFromMapFunc(func(ctx context.Context, obj client.Object) []reconcile.Request {
		return policiesOfCrew(ctx, cli, obj)
	})
}

// policiesOfCrew is the mapping enqueuePoliciesOnCrewChange applies.
func policiesOfCrew(ctx context.Context, cli client.Reader, obj client.Object) []reconcile.Request {
	return policyRequests(ctx, cli, obj.GetNamespace(), func(p *kubemootv1alpha1.CrewSchedulingPolicy) bool {
		return p.Spec.CrewRef == "" || p.Spec.CrewRef == obj.GetName()
	})
}

// enqueuePoliciesOnMootChange enqueues every CrewSchedulingPolicy of the namespace a changed Moot owns, since
// the Moot's allowedCrewArchetypes decides which CrewArchetype each crew runs on.
func enqueuePoliciesOnMootChange(cli client.Reader) handler.EventHandler {
	return handler.EnqueueRequestsFromMapFunc(func(ctx context.Context, obj client.Object) []reconcile.Request {
		return policiesOfMoot(ctx, cli, obj)
	})
}

// policiesOfMoot is the mapping enqueuePoliciesOnMootChange applies.
func policiesOfMoot(ctx context.Context, cli client.Reader, obj client.Object) []reconcile.Request {
	moot, ok := obj.(*kubemootv1alpha1.Moot)
	if !ok || moot.Status.Namespace == "" {
		return nil
	}
	return policyRequests(ctx, cli, moot.Status.Namespace, func(*kubemootv1alpha1.CrewSchedulingPolicy) bool { return true })
}

// enqueuePoliciesOnCrewArchetypeChange enqueues every CrewSchedulingPolicy, since a policy's phases are
// validated against the vocabulary of the CrewArchetype its crew runs on.
func enqueuePoliciesOnCrewArchetypeChange(cli client.Reader) handler.EventHandler {
	return handler.EnqueueRequestsFromMapFunc(func(ctx context.Context, obj client.Object) []reconcile.Request {
		return policiesOnCrewArchetype(ctx, cli, obj)
	})
}

// policiesOnCrewArchetype is the mapping enqueuePoliciesOnCrewArchetypeChange applies.
func policiesOnCrewArchetype(ctx context.Context, cli client.Reader, _ client.Object) []reconcile.Request {
	return policyRequests(ctx, cli, "", func(*kubemootv1alpha1.CrewSchedulingPolicy) bool { return true })
}

// policyRequests is a reconcile request for each policy of the namespace (every namespace when it is empty)
// that the filter keeps.
func policyRequests(ctx context.Context, cli client.Reader, namespace string, keep func(*kubemootv1alpha1.CrewSchedulingPolicy) bool) []reconcile.Request {
	policies := &kubemootv1alpha1.CrewSchedulingPolicyList{}
	if err := cli.List(ctx, policies, client.InNamespace(namespace)); err != nil {
		logf.FromContext(ctx).Error(err, "archetype propagation: list policies failed", "namespace", namespace)
		return nil
	}
	var reqs []reconcile.Request
	for i := range policies.Items {
		if keep(&policies.Items[i]) {
			reqs = append(reqs, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(&policies.Items[i])})
		}
	}
	return reqs
}

// agentsOnArchetype are the Agents whose prompt holds the files of the archetype a module belongs to: for a
// moot-archetype module the Agents of the Moots that run on it, for a crew-archetype module the Agents of the
// Crews that run on it (a role file only reaches an Agent of that role, but the Agent's hash is what changes).
func agentsOnArchetype(ctx context.Context, cli client.Reader, agents []kubemootv1alpha1.Agent, layer, name string) []reconcile.Request {
	var reqs []reconcile.Request
	for i := range agents {
		agent := &agents[i]
		moot, err := mootOf(ctx, cli, agent.Namespace)
		if err != nil {
			logf.FromContext(ctx).Error(err, "archetype propagation: read the Moot failed", "namespace", agent.Namespace)
			continue
		}
		if archetypeNameOnLayer(ctx, cli, agent, moot, layer) == name {
			reqs = append(reqs, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(agent)})
		}
	}
	return reqs
}

// archetypeNameOnLayer is the name of the archetype of the layer that applies to an agent: its Moot's
// MootArchetype for the moot-archetype layer, its Crew's CrewArchetype for the crew-archetype layer.
func archetypeNameOnLayer(ctx context.Context, cli client.Reader, agent *kubemootv1alpha1.Agent, moot *kubemootv1alpha1.Moot, layer string) string {
	if layer == string(promptlayers.LayerMootArchetype) {
		return chooseMootArchetype(moot).Name
	}
	crew, err := crewOfAgent(ctx, cli, agent)
	if err != nil {
		logf.FromContext(ctx).Error(err, "archetype propagation: read the Crew failed", "agent", agent.Name)
	}
	return chooseCrewArchetype(crew, moot).Name
}
