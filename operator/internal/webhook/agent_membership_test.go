/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package webhook

import (
	"context"
	"errors"
	"testing"

	admissionv1 "k8s.io/api/admission/v1"
	authenticationv1 "k8s.io/api/authentication/v1"
	authorizationv1 "k8s.io/api/authorization/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	aiv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/pkg/identity"
)

const (
	memberNS      = "team"
	memberUser    = "someone@example.org"
	pilotCrewName = "pilot"
)

// updaters says who may update which Crew, as the API server's RBAC would answer a SubjectAccessReview.
type updaters struct {
	// allowed maps a requester to the Crews it may update; "*" is any.
	allowed map[string][]string
	err     error
	asked   []authorizationv1.ResourceAttributes
}

func (u *updaters) Allowed(_ context.Context, id *identity.Identity, a authorizationv1.ResourceAttributes) (bool, error) {
	u.asked = append(u.asked, a)
	if u.err != nil {
		return false, u.err
	}
	for _, c := range u.allowed[id.Subject] {
		if c == "*" || c == a.Name {
			return a.Verb == "update" && a.Resource == "crews" && a.Namespace == memberNS, nil
		}
	}
	return false, nil
}

func agentIn(crew, account string) *aiv1alpha1.Agent {
	a := &aiv1alpha1.Agent{ObjectMeta: metav1.ObjectMeta{Name: "a", Namespace: memberNS}}
	if crew != "" {
		a.Labels = map[string]string{labelCrew: crew}
	}
	if account != "" {
		a.Spec.Deployment = &aiv1alpha1.DeploymentConfig{ServiceAccountName: account}
	}
	return a
}

func crewsExisting(t *testing.T, names ...string) client.Reader {
	t.Helper()
	b := fake.NewClientBuilder().WithScheme(testScheme(t))
	for _, n := range names {
		b = b.WithObjects(&aiv1alpha1.Crew{ObjectMeta: metav1.ObjectMeta{Name: n, Namespace: memberNS}})
	}
	return b.Build()
}

func requestBy(user string) context.Context {
	return admission.NewContextWithRequest(context.Background(), admission.Request{AdmissionRequest: admissionv1.AdmissionRequest{
		UserInfo: authenticationv1.UserInfo{Username: user},
	}})
}

func TestAnAgentJoinsACrewOnlyForSomeoneAllowedToUpdateThatCrew(t *testing.T) {
	az := &updaters{allowed: map[string][]string{memberUser: {pilotCrewName}, "admin": {"*"}}}
	v := &AgentValidator{Crews: crewsExisting(t, "pilot", "scout"), Authorizer: az}
	cases := map[string]struct {
		user  string
		agent *aiv1alpha1.Agent
		ok    bool
	}{
		"own crew":               {memberUser, agentIn("pilot", ""), true},
		"another crew of the ns": {memberUser, agentIn("scout", ""), false},
		"a crew that is not yet": {memberUser, agentIn("later", ""), false},
		"no crew at all":         {memberUser, agentIn("", ""), true},
		"cluster admin":          {"admin", agentIn("scout", ""), true},
		"stranger":               {"nobody", agentIn("pilot", ""), false},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := v.ValidateCreate(requestBy(c.user), c.agent)
			if (err == nil) != c.ok {
				t.Fatalf("err = %v, want ok=%v", err, c.ok)
			}
		})
	}
}

func TestRelabelingAnAgentIntoAnotherCrewIsCheckedAndAnUnchangedLabelIsNot(t *testing.T) {
	az := &updaters{allowed: map[string][]string{memberUser: {pilotCrewName}}}
	v := &AgentValidator{Crews: crewsExisting(t, "pilot", "scout"), Authorizer: az}
	if _, err := v.ValidateUpdate(requestBy(memberUser), agentIn("pilot", ""), agentIn("scout", "")); err == nil {
		t.Error("moving an Agent into a crew its requester may not update must be refused")
	}
	if _, err := v.ValidateUpdate(requestBy(memberUser), agentIn("", ""), agentIn("scout", "")); err == nil {
		t.Error("adding the label of a crew the requester may not update must be refused")
	}
	az.asked = nil
	// The operator patches an Agent's owner reference with the label unchanged: that needs nothing of the Crew.
	if _, err := v.ValidateUpdate(requestBy("system:serviceaccount:kubemoot-system:operator"), agentIn("scout", ""), agentIn("scout", "")); err != nil || len(az.asked) != 0 {
		t.Errorf("an update that keeps the label asks nothing: %v %v", err, az.asked)
	}
}

func TestAnAgentCannotRunAsAnotherCrewsAccount(t *testing.T) {
	az := &updaters{allowed: map[string][]string{memberUser: {pilotCrewName}}}
	v := &AgentValidator{Crews: crewsExisting(t, "pilot", "scout"), Authorizer: az}
	cases := map[string]struct {
		agent *aiv1alpha1.Agent
		ok    bool
	}{
		"another crew's account":     {agentIn("pilot", "scout-agents"), false},
		"another crew's, no label":   {agentIn("", "scout-agents"), false},
		"its own crew's account":     {agentIn("pilot", "pilot-agents"), true},
		"a custom account":           {agentIn("pilot", "my-reader"), true},
		"an -agents name of no crew": {agentIn("pilot", "ghost-agents"), true},
		"the bare suffix":            {agentIn("pilot", "-agents"), true},
		"no account named":           {agentIn("pilot", ""), true},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := v.ValidateCreate(requestBy(memberUser), c.agent)
			if (err == nil) != c.ok {
				t.Fatalf("err = %v, want ok=%v", err, c.ok)
			}
		})
	}
}

func TestMembershipFailsClosedWhenTheRequesterOrTheClusterCannotBeRead(t *testing.T) {
	az := &updaters{allowed: map[string][]string{memberUser: {"*"}}}
	v := &AgentValidator{Crews: crewsExisting(t, "pilot"), Authorizer: az}
	if _, err := v.ValidateCreate(context.Background(), agentIn("pilot", "")); err == nil {
		t.Error("a request with no requester cannot put an Agent in a Crew")
	}
	az.err = errors.New("api down")
	if _, err := v.ValidateCreate(requestBy(memberUser), agentIn("pilot", "")); err == nil {
		t.Error("an access review that fails is a refusal, not a pass")
	}
	// Without a label and an account there is nothing to check, so a failing review is not asked.
	if _, err := v.ValidateCreate(requestBy(memberUser), agentIn("", "")); err != nil {
		t.Errorf("an Agent in no crew needs nothing: %v", err)
	}
}

func TestTheSchemaOnlyValidatorMakesNoMembershipChecks(t *testing.T) {
	if _, err := (&AgentValidator{}).ValidateCreate(context.Background(), agentIn("scout", "scout-agents")); err != nil {
		t.Errorf("no cluster, no membership rules: %v", err)
	}
}
