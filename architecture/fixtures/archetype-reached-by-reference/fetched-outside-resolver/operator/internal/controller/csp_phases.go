package controller

import (
	"context"

	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

func phasesOf(ctx context.Context, c client.Client, name string) []kubemootv1alpha1.ArchetypePhase {
	arch := &kubemootv1alpha1.CrewArchetype{}
	if err := c.Get(ctx, types.NamespacedName{Name: name}, arch); err != nil {
		return nil
	}
	return arch.Spec.Phases
}
