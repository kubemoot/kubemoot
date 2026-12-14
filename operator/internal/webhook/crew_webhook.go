/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package webhook

import (
	"context"
	"errors"
	"fmt"
	"regexp"

	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	aiv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// +kubebuilder:webhook:path=/validate-kubemoot-ai-v1alpha1-crew,mutating=false,failurePolicy=fail,sideEffects=None,groups=kubemoot.ai,resources=crews,verbs=create;update,versions=v1alpha1,name=vcrew.kubemoot.ai,admissionReviewVersions=v1

// CrewValidator validates Crew resources. A new Crew's own ServiceAccount, <crew>-agents, must not already be
// the account of an Agent that is not in the Crew (the Agent webhook cannot refuse that when the Crew did not
// exist yet), so Agents is required; without it every Crew is refused, as for the Agent webhook. Only
// SchemaOnly, set by a test, skips the check.
type CrewValidator struct {
	// Agents reads the Agents of the Crew's namespace.
	Agents client.Reader
	// SchemaOnly skips the account check. For tests of the schema checks; production never sets it.
	SchemaOnly bool
}

var _ admission.Validator[*aiv1alpha1.Crew] = &CrewValidator{}

var dns1123Regex = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)

func (v *CrewValidator) ValidateCreate(ctx context.Context, crew *aiv1alpha1.Crew) (admission.Warnings, error) {
	if err := v.checkAccountFree(ctx, crew); err != nil {
		return nil, err
	}
	return validateCrew(crew)
}

// checkAccountFree refuses a new Crew when an Agent of its namespace, outside the Crew, already runs as the
// Crew's own ServiceAccount: the Moot store would admit that Agent's pods as the new Crew's.
func (v *CrewValidator) checkAccountFree(ctx context.Context, crew *aiv1alpha1.Crew) error {
	if v.SchemaOnly {
		return nil
	}
	if v.Agents == nil {
		return errors.New("the Crew webhook is not wired to the cluster, so it cannot check the Crew's ServiceAccount")
	}
	agents := &aiv1alpha1.AgentList{}
	if err := v.Agents.List(ctx, agents, client.InNamespace(crew.Namespace)); err != nil {
		return fmt.Errorf("could not check the Crew's ServiceAccount against the Agents: %w", err)
	}
	account := crew.Name + crewAccountSuffix
	// a template runs nothing, so its account is no conflict
	live := aiv1alpha1.LiveAgents(agents.Items)
	for i := range live {
		a := &live[i]
		if serviceAccountOf(a) == account && a.Labels[labelCrew] != crew.Name {
			return fmt.Errorf("the Agent %q already runs as ServiceAccount %q, which is the account of this Crew; "+
				"change the Agent's account first", a.Name, account)
		}
	}
	return nil
}

func (v *CrewValidator) ValidateUpdate(ctx context.Context, _, crew *aiv1alpha1.Crew) (admission.Warnings, error) {
	return validateCrew(crew)
}

func (v *CrewValidator) ValidateDelete(ctx context.Context, _ *aiv1alpha1.Crew) (admission.Warnings, error) {
	return nil, nil
}

func validateCrew(crew *aiv1alpha1.Crew) (admission.Warnings, error) {
	name := crew.Name

	if len(name) > 58 {
		return nil, fmt.Errorf("crew name %q exceeds 58 characters (operator adds crew- prefix, total must be under 63)", name)
	}

	if !dns1123Regex.MatchString(name) {
		return nil, fmt.Errorf("crew name %q is not DNS-1123 compliant: must consist of lowercase alphanumeric characters or '-', and must start and end with an alphanumeric character", name)
	}

	var warnings admission.Warnings
	if crew.Spec.Discussion != nil && crew.Spec.Discussion.IsEnabled() {
		hasCoordinator := false
		// Check labels for coordinator hint — but since we can't query agents here,
		// just warn about the common pitfall
		_ = hasCoordinator
		warnings = append(warnings, "discussion is enabled — ensure a coordinator agent exists for this crew, otherwise discussions may fail")
	}

	return warnings, nil
}
