package controller

import (
	"context"

	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

type archetypeChoice struct {
	Name      string
	Defaulted bool
}

func chooseCrewArchetype(crew *kubemootv1alpha1.Crew) archetypeChoice {
	if crew != nil && crew.Spec.Archetype != nil {
		return archetypeChoice{Name: crew.Spec.Archetype.Name}
	}
	return archetypeChoice{Name: "panel", Defaulted: true}
}

func crewArchetypeFor(ctx context.Context, c client.Reader, crew *kubemootv1alpha1.Crew) *kubemootv1alpha1.CrewArchetype {
	arch := &kubemootv1alpha1.CrewArchetype{}
	if err := c.Get(ctx, types.NamespacedName{Name: chooseCrewArchetype(crew).Name}, arch); err != nil {
		return nil
	}
	return arch
}
