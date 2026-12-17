package controller

import (
	"context"

	"sigs.k8s.io/controller-runtime/pkg/client"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

func mootArchetypeNames(ctx context.Context, c client.Client) []string {
	list := &kubemootv1alpha1.MootArchetypeList{}
	if err := c.List(ctx, list); err != nil {
		return nil
	}
	names := make([]string, 0, len(list.Items))
	for _, a := range list.Items {
		names = append(names, a.Name)
	}
	return names
}
