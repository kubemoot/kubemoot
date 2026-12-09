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
	"sort"
	"time"

	ctrl "sigs.k8s.io/controller-runtime"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/pkg/bus"
	"github.com/kubemoot/kubemoot/operator/pkg/mesh"
)

// contextRefresh is how often a Ready crew re-reads its agents' heartbeats, which carry
// the context figures. A heartbeat is not a Kubernetes object, so no watch wakes the
// reconcile when one changes; this poll is the refresh, not flow control.
const contextRefresh = 60 * time.Second

// heartbeatReader reads one key of the crew's agent state bucket (nil, nil when absent).
type heartbeatReader interface {
	GetKVValue(bucket, key string) ([]byte, error)
}

// reconcileContext records, from the agents' heartbeats, what each agent's context costs and
// the crew's sums. It states only what a heartbeat carried: an agent with no heartbeat, or one
// whose heartbeat has no context, is listed by name with no context, and the crew has no
// context while no agent has reported.
func (r *CrewReconciler) reconcileContext(crew *kubemootv1alpha1.Crew, agents []kubemootv1alpha1.Agent) {
	reader := r.heartbeatReader(crew.Namespace)
	if reader == nil {
		crew.Status.Agents, crew.Status.Context = nil, nil
		return
	}
	log := logf.Log.WithName("crew-context")
	previous := map[string]*kubemootv1alpha1.AgentContextStatus{}
	for _, a := range crew.Status.Agents {
		previous[a.Name] = a.Context
	}
	statuses := make([]kubemootv1alpha1.CrewAgentStatus, 0, len(agents))
	for i := range agents {
		id := mesh.Identity{Namespace: crew.Namespace, Crew: crew.Name, Agent: agents[i].Name}
		raw, err := reader.GetKVValue(id.StateBucket(), id.HeartbeatKey())
		ctx := contextOf(raw)
		if err != nil {
			// A failed read says nothing about the agent: keep what was last observed.
			log.V(1).Info("Could not read the agent's heartbeat", "agent", agents[i].Name, "error", err.Error())
			ctx = previous[agents[i].Name]
		}
		statuses = append(statuses, kubemootv1alpha1.CrewAgentStatus{Name: agents[i].Name, Context: ctx})
	}
	sort.Slice(statuses, func(a, b int) bool { return statuses[a].Name < statuses[b].Name })
	crew.Status.Agents = statuses
	crew.Status.Context = sumContext(statuses)
}

// withContextRefresh runs the status update and, while heartbeats can be read, asks for the next
// reconcile after contextRefresh unless the update already asked for an earlier one.
func (r *CrewReconciler) withContextRefresh(crew *kubemootv1alpha1.Crew, update func() (ctrl.Result, error)) (ctrl.Result, error) {
	result, err := update()
	if err == nil && result.RequeueAfter == 0 && r.heartbeatReader(crew.Namespace) != nil {
		result.RequeueAfter = contextRefresh
	}
	return result, err
}

// heartbeatReader is where the heartbeats are read: the test's reader, else the crew's
// namespace account when NATS is configured, else nothing.
func (r *CrewReconciler) heartbeatReader(namespace string) heartbeatReader {
	if r.heartbeats != nil {
		return r.heartbeats
	}
	if r.NATS == nil || !r.NATS.Configured() {
		return nil
	}
	return r.NATS.In(namespace)
}

// contextOf is the context figures of a heartbeat, nil when the heartbeat is absent,
// unreadable or carries none.
func contextOf(raw []byte) *kubemootv1alpha1.AgentContextStatus {
	if len(raw) == 0 {
		return nil
	}
	var beat bus.AgentHeartbeat
	if err := json.Unmarshal(raw, &beat); err != nil || beat.Context == nil {
		return nil
	}
	c := beat.Context
	out := &kubemootv1alpha1.AgentContextStatus{PromptChars: c.PromptChars, ToolChars: c.ToolChars, Tools: c.Tools}
	for _, m := range c.Models {
		out.Models = append(out.Models, kubemootv1alpha1.ModelContextStatus{
			Name: m.Name, LastPromptTokens: m.LastPromptTokens, AvgPromptTokens: m.AvgPromptTokens, Samples: m.Samples,
		})
	}
	sort.Slice(out.Models, func(a, b int) bool { return out.Models[a].Name < out.Models[b].Name })
	return out
}

// sumContext adds the characters of the agents that reported; nil when none did.
func sumContext(agents []kubemootv1alpha1.CrewAgentStatus) *kubemootv1alpha1.CrewContextStatus {
	var sum kubemootv1alpha1.CrewContextStatus
	for _, a := range agents {
		if a.Context == nil {
			continue
		}
		sum.PromptChars += a.Context.PromptChars
		sum.ToolChars += a.Context.ToolChars
		sum.ReportingAgents++
	}
	if sum.ReportingAgents == 0 {
		return nil
	}
	return &sum
}
