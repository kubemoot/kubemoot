/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package controller

import (
	"context"
	"fmt"
	"os"
	"slices"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// An archetype is reached by two references and no other path: Moot.spec.archetype names the
// MootArchetype that coordinates the Moot's crews, and Crew.spec.archetype names the CrewArchetype
// that coordinates a crew's agents. Unset means the install's default, which the operator chart
// passes in the two variables below. Everything that needs an archetype asks this file.
const (
	// envDefaultMootArchetype and envDefaultCrewArchetype carry the chart values
	// archetypes.defaultMoot and archetypes.defaultCrew.
	envDefaultMootArchetype = "KUBEMOOT_DEFAULT_MOOT_ARCHETYPE"
	envDefaultCrewArchetype = "KUBEMOOT_DEFAULT_CREW_ARCHETYPE"

	// fallbackMootArchetype and fallbackCrewArchetype apply when the chart passes no default.
	fallbackMootArchetype = "commons"
	fallbackCrewArchetype = "panel"

	reasonArchetypeNamed      = "ArchetypeNamed"
	reasonArchetypeDefaulted  = "ArchetypeDefaulted"
	reasonArchetypeNotAllowed = "ArchetypeNotAllowed"
	reasonArchetypeNotFound   = "ArchetypeNotFound"
	// reasonArchetypeRoleUnknown is the reason of the Agent condition ConditionArchetypeRole.
	reasonArchetypeRoleUnknown = "ArchetypeRoleUnknown"

	// ConditionArchetypeRole is the Agent condition that is False, with reason ArchetypeRoleUnknown,
	// while the crew's CrewArchetype does not declare the agent's discussRole: the agent takes only
	// the archetype's files that name no role.
	ConditionArchetypeRole = "ArchetypeRole"

	// labelArchetype names the archetype a PromptModule of an archetype layer belongs to.
	labelArchetype = "kubemoot.ai/archetype"
)

func envOr(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

// defaultMootArchetypeName is the MootArchetype of a Moot that names none.
func defaultMootArchetypeName() string {
	return envOr(envDefaultMootArchetype, fallbackMootArchetype)
}

// defaultCrewArchetypeName is the CrewArchetype of a Crew that names none.
func defaultCrewArchetypeName() string {
	return envOr(envDefaultCrewArchetype, fallbackCrewArchetype)
}

// archetypeChoice is the archetype a Moot or a Crew resolves to, and why.
type archetypeChoice struct {
	// Name is the archetype that applies.
	Name string
	// Defaulted is true when the resource named none and the install's default applies.
	Defaulted bool
	// Refused is the name the Crew asked for when the Moot's allowedCrewArchetypes does not list it;
	// Name is then the Moot's default.
	Refused string
}

// chooseMootArchetype is the MootArchetype of a Moot: the one it names, else the install's default.
func chooseMootArchetype(moot *kubemootv1alpha1.Moot) archetypeChoice {
	if moot != nil && moot.Spec.Archetype != nil && moot.Spec.Archetype.Name != "" {
		return archetypeChoice{Name: moot.Spec.Archetype.Name}
	}
	return archetypeChoice{Name: defaultMootArchetypeName(), Defaulted: true}
}

// mootDefaultCrewArchetype is the CrewArchetype a crew runs on when it names none or names one the Moot
// does not allow: the install's default when the Moot allows it, else the first one the Moot lists.
func mootDefaultCrewArchetype(moot *kubemootv1alpha1.Moot) string {
	def := defaultCrewArchetypeName()
	if moot == nil || len(moot.Spec.AllowedCrewArchetypes) == 0 || slices.Contains(moot.Spec.AllowedCrewArchetypes, def) {
		return def
	}
	return moot.Spec.AllowedCrewArchetypes[0]
}

// chooseCrewArchetype is the CrewArchetype of a crew: the one it names when the Moot allows it, else the
// Moot's default. A nil crew (an agent with none) takes the Moot's default.
func chooseCrewArchetype(crew *kubemootv1alpha1.Crew, moot *kubemootv1alpha1.Moot) archetypeChoice {
	def := mootDefaultCrewArchetype(moot)
	if crew == nil || crew.Spec.Archetype == nil || crew.Spec.Archetype.Name == "" {
		return archetypeChoice{Name: def, Defaulted: true}
	}
	named := crew.Spec.Archetype.Name
	if moot != nil && len(moot.Spec.AllowedCrewArchetypes) > 0 && !slices.Contains(moot.Spec.AllowedCrewArchetypes, named) {
		return archetypeChoice{Name: def, Refused: named}
	}
	return archetypeChoice{Name: named}
}

// crewOfAgent is the Crew an Agent belongs to, found through its kubemoot.ai/crew label: nil with no error when the
// agent names none or the Crew does not exist, and the error when the read fails.
func crewOfAgent(ctx context.Context, c client.Reader, agent *kubemootv1alpha1.Agent) (*kubemootv1alpha1.Crew, error) {
	name := agent.Labels[labelCrew]
	if name == "" {
		return nil, nil
	}
	crew := &kubemootv1alpha1.Crew{}
	if err := c.Get(ctx, types.NamespacedName{Namespace: agent.Namespace, Name: name}, crew); err != nil {
		return nil, client.IgnoreNotFound(err)
	}
	return crew, nil
}

// getArchetype reads the cluster-scoped archetype of the given name into obj. It reports false, with no error, when
// the archetype is not installed; any other failure is returned, so a transient read never reads as "not installed".
func getArchetype(ctx context.Context, c client.Reader, name string, obj client.Object) (bool, error) {
	err := c.Get(ctx, types.NamespacedName{Name: name}, obj)
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	return err == nil, err
}

// crewArchetypeWith is the CrewArchetype a crew runs on in a known Moot, with the choice that led to it. The
// archetype is nil when it is not installed. The crew and the Moot may be nil.
func crewArchetypeWith(ctx context.Context, c client.Reader, crew *kubemootv1alpha1.Crew, moot *kubemootv1alpha1.Moot) (*kubemootv1alpha1.CrewArchetype, archetypeChoice, error) {
	choice := chooseCrewArchetype(crew, moot)
	arch := &kubemootv1alpha1.CrewArchetype{}
	found, err := getArchetype(ctx, c, choice.Name, arch)
	if err != nil || !found {
		return nil, choice, err
	}
	return arch, choice, nil
}

// crewArchetypeFor is crewArchetypeWith for the Moot that owns the namespace. A failed read of the Moot is returned.
func crewArchetypeFor(ctx context.Context, c client.Reader, namespace string, crew *kubemootv1alpha1.Crew) (*kubemootv1alpha1.CrewArchetype, archetypeChoice, error) {
	moot, err := mootOf(ctx, c, namespace)
	if err != nil {
		return nil, archetypeChoice{}, fmt.Errorf("reading the Moot of namespace %s: %w", namespace, err)
	}
	return crewArchetypeWith(ctx, c, crew, moot)
}

// mootArchetypeWith is the MootArchetype of a known Moot, nil when it is not installed.
func mootArchetypeWith(ctx context.Context, c client.Reader, moot *kubemootv1alpha1.Moot) (*kubemootv1alpha1.MootArchetype, archetypeChoice, error) {
	choice := chooseMootArchetype(moot)
	arch := &kubemootv1alpha1.MootArchetype{}
	found, err := getArchetype(ctx, c, choice.Name, arch)
	if err != nil || !found {
		return nil, choice, err
	}
	return arch, choice, nil
}

// mootArchetypeFor is mootArchetypeWith for the Moot that owns the namespace. A failed read of the Moot is returned.
func mootArchetypeFor(ctx context.Context, c client.Reader, namespace string) (*kubemootv1alpha1.MootArchetype, error) {
	moot, err := mootOf(ctx, c, namespace)
	if err != nil {
		return nil, fmt.Errorf("reading the Moot of namespace %s: %w", namespace, err)
	}
	arch, _, err := mootArchetypeWith(ctx, c, moot)
	return arch, err
}

// archetypeCondition builds the ArchetypeResolved condition of a resource for a choice.
// found is whether the archetype is installed; kind is MootArchetype or CrewArchetype.
func archetypeCondition(choice archetypeChoice, found bool, kind string) metav1.Condition {
	switch {
	case choice.Refused != "":
		return metav1.Condition{Type: kubemootv1alpha1.ConditionArchetypeResolved, Status: metav1.ConditionFalse, Reason: reasonArchetypeNotAllowed,
			Message: fmt.Sprintf("%s %q is not in the Moot's allowedCrewArchetypes; %q applies instead", kind, choice.Refused, choice.Name)}
	case !found:
		return metav1.Condition{Type: kubemootv1alpha1.ConditionArchetypeResolved, Status: metav1.ConditionFalse, Reason: reasonArchetypeNotFound,
			Message: fmt.Sprintf("%s %q is not installed, so no archetype files reach the agents", kind, choice.Name)}
	case choice.Defaulted:
		return metav1.Condition{Type: kubemootv1alpha1.ConditionArchetypeResolved, Status: metav1.ConditionTrue, Reason: reasonArchetypeDefaulted,
			Message: fmt.Sprintf("spec.archetype names no %s, so the install's default %q applies; name one to choose how it is coordinated", kind, choice.Name)}
	}
	return metav1.Condition{Type: kubemootv1alpha1.ConditionArchetypeResolved, Status: metav1.ConditionTrue, Reason: reasonArchetypeNamed,
		Message: fmt.Sprintf("%s %q applies", kind, choice.Name)}
}

// resolvedArchetypeName is the archetype that applies, for status.archetype: its name when it is installed, empty when it
// is not, since nothing then reaches the agents. A refused crew archetype reports the Moot's default that applies instead.
func resolvedArchetypeName(choice archetypeChoice, found bool) string {
	if !found {
		return ""
	}
	return choice.Name
}

// setArchetypeCondition records the ArchetypeResolved condition at the generation.
func setArchetypeCondition(conds *[]metav1.Condition, generation int64, c metav1.Condition) {
	c.ObservedGeneration = generation
	meta.SetStatusCondition(conds, c)
}
