package controller

import (
	"context"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// qualityEvidenceEnvVars reads the archetype's default itself instead of asking the resolver.
func (r *AgentReconciler) qualityEvidenceEnvVars(ctx context.Context, arch *kubemootv1alpha1.CrewArchetype) []string {
	if arch.Spec.Scheduling != nil {
		return []string{"default"}
	}
	return nil
}
