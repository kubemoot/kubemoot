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
	"strings"

	authorizationv1 "k8s.io/api/authorization/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	aiv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/pkg/identity"
)

// +kubebuilder:webhook:path=/validate-kubemoot-ai-v1alpha1-agent,mutating=false,failurePolicy=fail,sideEffects=None,groups=kubemoot.ai,resources=agents,verbs=create;update,versions=v1alpha1,name=vagent.kubemoot.ai,admissionReviewVersions=v1

const (
	// labelCrew puts an Agent in a Crew. The Moot store admits an Agent's pods as that crew, so who may set it
	// is who may speak for the crew in the store.
	labelCrew = "kubemoot.ai/crew"
	// crewAccountSuffix ends the name of a crew's own ServiceAccount (see the controller's crewAgentServiceAccount).
	crewAccountSuffix = "-agents"
)

// AgentValidator validates Agent resources. The membership rules need the cluster, so Crews and Authorizer
// are required: without them the validator refuses every Agent (the webhook's failurePolicy is fail), so a
// wiring mistake never silently turns the rules off. Only SchemaOnly, set by a test, skips them.
type AgentValidator struct {
	// SchemaOnly skips the membership rules. For tests of the schema checks; production never sets it.
	SchemaOnly bool
	// Crews reads the Crews of the Agent's namespace.
	Crews client.Reader
	// Authorizer asks the API server whether the requester may update a Crew, with a SubjectAccessReview.
	Authorizer identity.Authorizer
}

var _ admission.Validator[*aiv1alpha1.Agent] = &AgentValidator{}

func (v *AgentValidator) ValidateCreate(ctx context.Context, agent *aiv1alpha1.Agent) (admission.Warnings, error) {
	if err := v.checkMembership(ctx, nil, agent); err != nil {
		return nil, err
	}
	return validateAgent(agent)
}

func (v *AgentValidator) ValidateUpdate(ctx context.Context, old, agent *aiv1alpha1.Agent) (admission.Warnings, error) {
	if err := v.checkMembership(ctx, old, agent); err != nil {
		return nil, err
	}
	return validateAgent(agent)
}

func (v *AgentValidator) ValidateDelete(ctx context.Context, _ *aiv1alpha1.Agent) (admission.Warnings, error) {
	return nil, nil
}

// checkMembership keeps an Agent from speaking for a crew it does not belong to. Membership is not a label
// anyone who can create an Agent may set: (1) putting an Agent in a Crew, on create or when the label changes,
// takes the right to update that Crew (the same right an edit of the crew's memory takes); (2) an Agent may not
// run as the ServiceAccount of another crew of the namespace. An update that changes neither is not checked, so
// the operator's own writes to an existing Agent (its owner reference, its status) need nothing from the Crew.
func (v *AgentValidator) checkMembership(ctx context.Context, old, agent *aiv1alpha1.Agent) error {
	if v.SchemaOnly {
		return nil
	}
	if v.Crews == nil || v.Authorizer == nil {
		return errors.New("the Agent webhook is not wired to the cluster, so it cannot check who may put an Agent in a Crew")
	}
	crew := agent.Labels[labelCrew]
	if crew != "" && (old == nil || old.Labels[labelCrew] != crew) {
		if err := v.mayUpdateCrew(ctx, agent.Namespace, crew); err != nil {
			return err
		}
	}
	if account := serviceAccountOf(agent); account != "" && accountOrCrewChanged(old, agent) {
		return v.checkAccount(ctx, agent.Namespace, crew, account)
	}
	return nil
}

// accountOrCrewChanged is true on create and when an update changes the Agent's account or its crew.
func accountOrCrewChanged(old, agent *aiv1alpha1.Agent) bool {
	return old == nil || serviceAccountOf(old) != serviceAccountOf(agent) || old.Labels[labelCrew] != agent.Labels[labelCrew]
}

func serviceAccountOf(agent *aiv1alpha1.Agent) string {
	if agent.Spec.Deployment == nil {
		return ""
	}
	return agent.Spec.Deployment.ServiceAccountName
}

// mayUpdateCrew refuses unless the requester of this admission may update the Crew, which need not exist yet
// (the Crew and its Agents are often applied together, and a grant by name covers the Crew to come).
func (v *AgentValidator) mayUpdateCrew(ctx context.Context, namespace, crew string) error {
	req, err := admission.RequestFromContext(ctx)
	if err != nil {
		return errors.New("the requester of this Agent is unknown, so it cannot be put in a Crew")
	}
	who := &identity.Identity{
		Subject: req.UserInfo.Username, UID: req.UserInfo.UID, Groups: req.UserInfo.Groups, Extra: map[string][]string{},
	}
	for k, vals := range req.UserInfo.Extra {
		who.Extra[k] = vals
	}
	ok, err := v.Authorizer.Allowed(ctx, who, authorizationv1.ResourceAttributes{
		Namespace: namespace, Verb: "update", Group: aiv1alpha1.GroupVersion.Group, Resource: "crews", Name: crew,
	})
	if err != nil {
		return fmt.Errorf("could not check that the requester may update Crew %q: %w", crew, err)
	}
	if !ok {
		return fmt.Errorf("the label %s=%s puts this Agent in Crew %q, which only someone allowed to update that Crew may do",
			labelCrew, crew, crew)
	}
	return nil
}

// checkAccount refuses a ServiceAccount named "<other>-agents" when Crew "other" exists and is not this
// Agent's crew: that account is other's own, and the store takes its pods for other's.
func (v *AgentValidator) checkAccount(ctx context.Context, namespace, crew, account string) error {
	other, ok := strings.CutSuffix(account, crewAccountSuffix)
	if !ok || other == "" || other == crew {
		return nil
	}
	err := v.Crews.Get(ctx, client.ObjectKey{Namespace: namespace, Name: other}, &aiv1alpha1.Crew{})
	switch {
	case apierrors.IsNotFound(err):
		return nil
	case err != nil:
		return fmt.Errorf("could not check whether ServiceAccount %q belongs to a Crew: %w", account, err)
	}
	return fmt.Errorf("ServiceAccount %q is the account of Crew %q, and this Agent is not in that Crew", account, other)
}

func validateAgent(agent *aiv1alpha1.Agent) (admission.Warnings, error) {
	// Scheduler v2: agents declare spec.capabilities (open string set) rather
	// than specific model bindings. No validation on capabilities yet — they
	// are validated indirectly by CrewSchedulingPolicy require/prefer rules
	// at scheduling time. Returning no-op preserves the webhook surface for
	// future v2-era validation without rejecting any current Agent shapes.
	_ = agent
	return nil, nil
}
