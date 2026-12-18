package controller

import (
	"context"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// qualityEvidenceEnvVars takes the policy of the agent's crew from the resolver, through agentPolicy.
func (r *AgentReconciler) qualityEvidenceEnvVars(ctx context.Context, agent *kubemootv1alpha1.Agent) []string {
	if p := r.agentPolicy(ctx, agent); p != nil && p.Spec.QualityEvidence != nil {
		return []string{"set"}
	}
	return nil
}
