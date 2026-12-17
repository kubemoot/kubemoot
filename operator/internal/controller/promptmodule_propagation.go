/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

// promptmodule_propagation.go wires PromptModule changes to the agents that
// reference them. Each agent's system.txt is assembled during Agent reconcile
// from the PromptModules listed in Agent.spec.promptRefs
// (agent_controller.assembleSystemPrompt). Without a watch, editing a
// PromptModule -- the canonical way agent behavior is defined in this system --
// would not re-render system.txt or roll the agent until the next unrelated
// Agent change or the (multi-hour) informer resync, so prompt edits looked like
// no-ops. This handler re-reconciles every Agent that references the changed
// PromptModule the moment it changes. See "Operator Does Not Propagate
// PromptModule Changes to Agents".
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

// enqueueAgentsOnPromptModuleChange returns an event handler that enqueues every
// Agent referencing a changed PromptModule (same namespace, name in promptRefs).
// PromptModule edits are rare, so listing per event is cheap.
func enqueueAgentsOnPromptModuleChange(cli client.Client) handler.EventHandler {
	return handler.EnqueueRequestsFromMapFunc(func(ctx context.Context, obj client.Object) []reconcile.Request {
		return mapPromptModuleToAgentRequests(ctx, cli, obj)
	})
}

// mapPromptModuleToAgentRequests lists the Agents in the PromptModule's
// namespace whose spec.promptRefs include it and returns reconcile requests for
// them. Resumes carry only declared fields, so a module edit does not reach the
// coordinator. Non-PromptModule objects -> nil.
func mapPromptModuleToAgentRequests(ctx context.Context, cli client.Client, obj client.Object) []reconcile.Request {
	pm, ok := obj.(*kubemootv1alpha1.PromptModule)
	if !ok {
		return nil
	}
	log := logf.FromContext(ctx)
	if kind, isDefault := defaultModuleKind(pm); isDefault {
		return defaultModuleRequests(ctx, cli, kind)
	}
	agents := &kubemootv1alpha1.AgentList{}
	if err := cli.List(ctx, agents, agentListScope(pm)...); err != nil {
		log.Error(err, "PromptModule propagation: list agents failed", "promptModule", pm.Name)
		return nil
	}
	if isArchetypeLayerModule(pm) && pm.Labels[labelArchetype] != "" {
		return agentsOnArchetype(ctx, cli, agents.Items, pm.Labels[labelLayer], pm.Labels[labelArchetype])
	}
	reqs := make([]reconcile.Request, 0)
	for i := range agents.Items {
		a := &agents.Items[i]
		if !usesPromptModule(a, pm) {
			continue
		}
		reqs = append(reqs, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(a)})
	}
	if len(reqs) > 0 {
		log.Info("PromptModule changed; enqueueing agent reconciles",
			"promptModule", pm.Name, "count", len(reqs))
	}
	return reqs
}

// agentListScope is where the agents a module can reach are listed: every namespace for a base or archetype
// file, which the operator's namespace holds for the whole cluster, else the module's own.
func agentListScope(pm *kubemootv1alpha1.PromptModule) []client.ListOption {
	if isBaseLayerModule(pm) || isArchetypeLayerModule(pm) {
		return nil
	}
	return []client.ListOption{client.InNamespace(pm.Namespace)}
}

// isArchetypeLayerModule reports whether the module is a file of an archetype: labelled moot-archetype or
// crew-archetype, in the operator's namespace, where the chart renders them. One with no archetype label
// names no archetype to match, so it reaches every agent like a base module.
func isArchetypeLayerModule(pm *kubemootv1alpha1.PromptModule) bool {
	layer := promptlayers.Layer(pm.Labels[labelLayer])
	return (layer == promptlayers.LayerMootArchetype || layer == promptlayers.LayerCrewArchetype) && pm.Namespace == operatorNamespace()
}

// isBaseLayerModule reports whether the module is in the base layer: labelled base, in the
// operator's namespace. Every agent of the cluster reads it.
func isBaseLayerModule(pm *kubemootv1alpha1.PromptModule) bool {
	if pm.Namespace != operatorNamespace() {
		return false
	}
	if isArchetypeLayerModule(pm) {
		return pm.Labels[labelArchetype] == ""
	}
	return pm.Labels[labelLayer] == string(promptlayers.LayerBase)
}

// usesPromptModule reports whether a module is one the agent's prompt is built from: listed in
// its promptRefs, in the base layer, a moot-layer module of its namespace, or an agent-layer
// module that names it. The agent is in the module's namespace unless the module is base.
func usesPromptModule(agent *kubemootv1alpha1.Agent, pm *kubemootv1alpha1.PromptModule) bool {
	if isBaseLayerModule(pm) {
		return true
	}
	if agent.Namespace != pm.Namespace {
		return false
	}
	switch promptlayers.Layer(pm.Labels[labelLayer]) {
	case promptlayers.LayerMoot:
		return true
	case promptlayers.LayerAgent:
		if pm.Labels[labelAgent] == agent.Name {
			return true
		}
	}
	return referencesPromptModule(agent, pm.Name)
}

// referencesPromptModule reports whether the agent lists the named PromptModule
// in spec.prompt.promptRefs.
func referencesPromptModule(agent *kubemootv1alpha1.Agent, name string) bool {
	for _, ref := range agent.Spec.PromptRefs {
		if ref == name {
			return true
		}
	}
	return false
}

// defaultModuleRequests enqueues the Agents of every namespace that are in the kind's mode and
// have no module of their own for it: the module they are given is the changed default, though
// no promptRefs lists it.
func defaultModuleRequests(ctx context.Context, cli client.Client, kind internalKind) []reconcile.Request {
	log := logf.FromContext(ctx)
	agents := &kubemootv1alpha1.AgentList{}
	if err := cli.List(ctx, agents); err != nil {
		log.Error(err, "Default PromptModule propagation: list agents failed", "kind", kind.name)
		return nil
	}
	reqs := make([]reconcile.Request, 0)
	for i := range agents.Items {
		a := &agents.Items[i]
		if !kind.in(internalAgentKinds(a)) {
			continue
		}
		own, err := loadPromptModules(ctx, cli, a.Namespace, a.Spec.PromptRefs)
		if err != nil || answersKind(own, kind) {
			continue
		}
		reqs = append(reqs, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(a)})
	}
	if len(reqs) > 0 {
		log.Info("Default PromptModule changed; enqueueing agent reconciles", "kind", kind.name, "count", len(reqs))
	}
	return reqs
}
