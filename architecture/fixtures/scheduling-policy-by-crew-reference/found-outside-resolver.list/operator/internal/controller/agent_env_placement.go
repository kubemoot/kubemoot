package controller

import (
	"context"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// qualityEvidenceEnvVars lists the namespace's policies and takes the first one that carries the crew's label.
func (r *AgentReconciler) qualityEvidenceEnvVars(ctx context.Context, agent *kubemootv1alpha1.Agent) []string {
	policies := &kubemootv1alpha1.CrewSchedulingPolicyList{}
	if err := r.List(ctx, policies, client.InNamespace(agent.Namespace)); err != nil {
		return nil
	}
	for _, p := range policies.Items {
		if p.Labels["kubemoot.ai/crew"] == agent.Labels["kubemoot.ai/crew"] {
			return []string{p.Name}
		}
	}
	return nil
}
