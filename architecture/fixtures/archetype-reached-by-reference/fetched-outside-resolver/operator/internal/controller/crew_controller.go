package controller

import (
	"context"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

func (r *CrewReconciler) reconcileArchetype(ctx context.Context, crew *kubemootv1alpha1.Crew) {
	arch := crewArchetypeFor(ctx, r.Client, crew)
	_ = arch
}
