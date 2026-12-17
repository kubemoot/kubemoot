package webhook

import (
	"context"

	"sigs.k8s.io/controller-runtime/pkg/client"

	aiv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

func crewArchetypeSignals(ctx context.Context, c client.Reader, name string) (map[string]bool, error) {
	arch := &aiv1alpha1.CrewArchetype{}
	if err := c.Get(ctx, client.ObjectKey{Name: name}, arch); err != nil {
		return nil, err
	}
	names := map[string]bool{}
	for _, s := range arch.Spec.Signals {
		names[s.Name] = true
	}
	return names, nil
}
