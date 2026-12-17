package controller

import (
	"context"

	"sigs.k8s.io/controller-runtime/pkg/client"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

const labelArchetype = "kubemoot.ai/archetype"

func archetypeOfFile(pm *kubemootv1alpha1.PromptModule) string {
	return pm.Labels[labelArchetype]
}

func filesOf(ctx context.Context, c client.Reader, name string) ([]kubemootv1alpha1.PromptModule, error) {
	list := &kubemootv1alpha1.PromptModuleList{}
	err := c.List(ctx, list, client.MatchingLabels{labelArchetype: name})
	return list.Items, err
}
