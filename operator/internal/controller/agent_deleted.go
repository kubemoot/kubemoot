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

	"sigs.k8s.io/controller-runtime/pkg/client"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// agentFinalizerRetired is a finalizer earlier operators put on Agents. Nothing adds it now: the
// Agent's workloads go with it through their owner references.
const agentFinalizerRetired = "kubemoot.ai/agent-finalizer"

// reconcileDeletedAgent answers whether the Agent is being deleted, which ends its reconcile: building
// its workloads again would hold up the garbage collector. It releases the retired finalizer, which
// no other code clears, so an Agent that carries it would otherwise never go away.
func (r *AgentReconciler) reconcileDeletedAgent(ctx context.Context, agent *kubemootv1alpha1.Agent) (bool, error) {
	if agent.DeletionTimestamp.IsZero() {
		return false, nil
	}
	return true, client.IgnoreNotFound(removeFinalizer(ctx, r.Client, agent, agentFinalizerRetired))
}
