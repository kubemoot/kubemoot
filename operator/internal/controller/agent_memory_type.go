package controller

import (
	"context"

	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

const (
	// memoryTypeRemoved is the spec.memory.type value an earlier release offered and this one does not.
	memoryTypeRemoved = "redis"
	// memoryTypeDefault is the type a removed value is replaced with.
	memoryTypeDefault = "in-memory"
	// reasonMemoryTypeRemoved is the reason of the Warning event naming the change.
	reasonMemoryTypeRemoved = "MemoryTypeRemoved"
)

// retireRemovedMemoryType moves an Agent stored with spec.memory.type "redis" to the default type. The
// schema no longer lists redis, so the API server would refuse every later update of such an Agent, the
// operator's own writes included. The patch sets a valid value, so it is admitted. A Warning event names the
// change, and the in-memory backend is what the Agent already ran on, because the runtime never read the
// field. It returns whether it changed the Agent.
func (r *AgentReconciler) retireRemovedMemoryType(ctx context.Context, agent *kubemootv1alpha1.Agent) (bool, error) {
	if agent.Spec.Memory == nil || agent.Spec.Memory.Type != memoryTypeRemoved {
		return false, nil
	}
	base := agent.DeepCopy()
	agent.Spec.Memory.Type = memoryTypeDefault
	if err := r.Patch(ctx, agent, client.MergeFrom(base)); err != nil {
		agent.Spec.Memory.Type = memoryTypeRemoved
		return false, client.IgnoreNotFound(err)
	}
	if r.Recorder != nil {
		r.Recorder.Eventf(agent, nil, corev1.EventTypeWarning, reasonMemoryTypeRemoved, "Reconcile",
			"spec.memory.type %q is no longer offered; the Agent now uses %q. Remove spec.memory.type or set it to %q or %q.",
			memoryTypeRemoved, memoryTypeDefault, memoryTypeDefault, "postgres")
	}
	return true, nil
}
