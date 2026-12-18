package controller

import (
	"context"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const crewSchedulingPolicyRefIndex = "spec.schedulingPolicyRef"

// IndexCrewSchedulingPolicyRef indexes the Crews by the policy they name, to ask which crews name a policy.
func IndexCrewSchedulingPolicyRef(ctx context.Context, indexer client.FieldIndexer) error {
	return indexer.IndexField(ctx, &kubemootv1alpha1.Crew{}, crewSchedulingPolicyRefIndex, func(obj client.Object) []string {
		crew, ok := obj.(*kubemootv1alpha1.Crew)
		if !ok || crew.Spec.SchedulingPolicyRef == "" {
			return nil
		}
		return []string{crew.Spec.SchedulingPolicyRef}
	})
}
