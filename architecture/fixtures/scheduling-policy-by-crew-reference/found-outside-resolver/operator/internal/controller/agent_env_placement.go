package controller

import (
	"context"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"k8s.io/apimachinery/pkg/types"
)

// qualityEvidenceEnvVars reads the crew's policy name itself instead of asking the resolver.
func (r *AgentReconciler) qualityEvidenceEnvVars(ctx context.Context, crew *kubemootv1alpha1.Crew) []string {
	p := &kubemootv1alpha1.CrewSchedulingPolicy{}
	if err := r.Get(ctx, types.NamespacedName{Namespace: crew.Namespace, Name: crew.Spec.SchedulingPolicyRef}, p); err != nil {
		return nil
	}
	return []string{p.Name}
}
