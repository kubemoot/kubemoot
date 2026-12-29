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
	"reflect"
	"slices"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/internal/gateway"
)

const callingServer = "search-mcp"

func callingServerObject(tools ...string) *kubemootv1alpha1.MCPServer {
	s := authzServerObject(callingServer)
	s.Spec.CallsTools = tools
	return s
}

func TestAGatewayMayCreateTokenReviewsAndNothingElse(t *testing.T) {
	ctx := context.Background()
	r, _ := authzReconciler(t)
	gw := authzGatewayObject()
	if err := r.ensureGatewayReviewRBAC(ctx, gw, runningAs(gatewayAccountName(gw))); err != nil {
		t.Fatal(err)
	}
	key := client.ObjectKey{Name: gatewayReviewRBACName(gw)}
	role := &rbacv1.ClusterRole{}
	binding := &rbacv1.ClusterRoleBinding{}
	if err := r.Get(ctx, key, role); err != nil {
		t.Fatal(err)
	}
	if err := r.Get(ctx, key, binding); err != nil {
		t.Fatal(err)
	}
	assertOnlyCreatesTokenReviews(t, role)
	assertSubjects(t, binding, gatewayAccountName(gw))
	broker := credentialBrokerAccountName(gw.Name)
	if err := r.ensureGatewayReviewRBAC(ctx, gw, runningAs(broker)); err != nil {
		t.Fatal(err)
	}
	if err := r.Get(ctx, key, binding); err != nil {
		t.Fatal(err)
	}
	assertSubjects(t, binding, gatewayAccountName(gw), broker)
	if err := r.removeGatewayReviewRBAC(ctx, gw); err != nil {
		t.Fatal(err)
	}
	if err := r.Get(ctx, key, role); !apierrors.IsNotFound(err) {
		t.Errorf("the ClusterRole stayed: %v", err)
	}
	if err := r.removeGatewayReviewRBAC(ctx, gw); err != nil {
		t.Errorf("removing what is gone: %v", err)
	}
}

func assertOnlyCreatesTokenReviews(t *testing.T, role *rbacv1.ClusterRole) {
	t.Helper()
	want := []rbacv1.PolicyRule{{APIGroups: []string{authenticationGroup}, Resources: []string{tokenReviewsResource},
		Verbs: []string{"create"}}}
	if !reflect.DeepEqual(role.Rules, want) {
		t.Errorf("rules = %+v", role.Rules)
	}
}

func runningAs(account string) *appsv1.Deployment {
	d := &appsv1.Deployment{}
	d.Spec.Template.Spec.ServiceAccountName = account
	return d
}

func assertSubjects(t *testing.T, binding *rbacv1.ClusterRoleBinding, accounts ...string) {
	t.Helper()
	got := make([]string, 0, len(binding.Subjects))
	for _, s := range binding.Subjects {
		got = append(got, s.Namespace+"/"+s.Name)
	}
	want := make([]string, 0, len(accounts))
	for _, a := range accounts {
		want = append(want, authzNS+"/"+a)
	}
	if !slices.Equal(got, want) {
		t.Errorf("subjects = %v, want %v", got, want)
	}
}

func TestAnotherImplementationIsGivenNoTokenReviewRight(t *testing.T) {
	ctx := context.Background()
	r, _ := authzReconciler(t)
	gw := authzGatewayObject()
	gw.Spec.Implementation = kubemootv1alpha1.ImplementationDocker
	if err := r.ensureGatewayReviewRBAC(ctx, gw, runningAs(gatewayAccountName(gw))); err != nil {
		t.Fatal(err)
	}
	if err := r.Get(ctx, client.ObjectKey{Name: gatewayReviewRBACName(gw)}, &rbacv1.ClusterRole{}); !apierrors.IsNotFound(err) {
		t.Errorf("got a ClusterRole: %v", err)
	}
}

func TestACallingServerIsACallerWithExactlyTheToolsItNames(t *testing.T) {
	server := callingServerObject(serverOne + "/" + toolEcho)
	account := serverCallerAccount(server)
	agent := authzAgent("a1", []string{toolSum}, nil)
	r, _ := authzReconciler(t, authzAccountObject(authzAccount), authzAccountObject(account), crewNamed(authzCrew), agent, server)

	syncOnce(t, r, *authzServerObject(serverOne, toolEcho, toolSum))

	list := listedCallers(t, r)
	subject := "system:serviceaccount:" + authzNS + ":" + account
	if got := list.Callers[subject]; !slices.Equal(got, []gateway.CallerTool{{Server: serverOne, Tool: toolEcho}}) {
		t.Errorf("tools of the server = %v", got)
	}
	agentFolder := crewFolder(authzNS, agent.Labels[labelCrew])
	if !slices.Equal(list.Folders[callerSubject], []string{agentFolder}) {
		t.Errorf("folders of the agent = %v, want %v", list.Folders[callerSubject], agentFolder)
	}
	if !slices.Equal(list.Folders[subject], []string{agentFolder}) {
		t.Errorf("folders of the server = %v, want the crew of the namespace", list.Folders[subject])
	}
}

func TestTheDefaultAccountIsNeverACaller(t *testing.T) {
	server := callingServerObject(serverOne + "/" + toolEcho)
	server.Spec.ServiceAccountName = defaultAgentAccount
	r, _ := authzReconciler(t, authzAccountObject(defaultAgentAccount), server)

	syncOnce(t, r, *authzServerObject(serverOne, toolEcho))

	if got := listedCallers(t, r).Callers; len(got) != 0 {
		t.Errorf("callers = %v", got)
	}
}

func TestACallingServerGetsAnAccountOfItsOwnAndTheTokenInItsContainer(t *testing.T) {
	ctx := context.Background()
	s := callingServerObject(serverOne + "/" + toolEcho)
	s.Spec.Image = "example.test/search:1"
	r, _ := authzReconciler(t)
	mr := &MCPServerReconciler{Client: r.Client, Scheme: r.Scheme, ConfigCache: NewConfigCache()}

	if err := mr.ensureCallerAccount(ctx, s); err != nil {
		t.Fatal(err)
	}
	sa := &corev1.ServiceAccount{}
	if err := r.Get(ctx, client.ObjectKey{Namespace: authzNS, Name: serverCallerAccount(s)}, sa); err != nil {
		t.Fatal(err)
	}
	d := mr.buildDeployment(s)
	spec := d.Spec.Template.Spec
	if spec.ServiceAccountName != sa.Name || d.Spec.Template.Labels[labelGatewayCaller] != valueTrue {
		t.Errorf("account %q labels %v", spec.ServiceAccountName, d.Spec.Template.Labels)
	}
	if _, ok := d.Spec.Selector.MatchLabels[labelGatewayCaller]; ok {
		t.Error("the Deployment's selector, which cannot change, took the label")
	}
	assertGatewayToken(t, spec)
}

func assertGatewayToken(t *testing.T, spec corev1.PodSpec) {
	t.Helper()
	c := spec.Containers[0]
	named := slices.ContainsFunc(c.Env, func(e corev1.EnvVar) bool {
		return e.Name == envToolGatewayTokenFile && e.Value == toolGatewayTokenFile
	})
	mounted := slices.ContainsFunc(c.VolumeMounts, func(m corev1.VolumeMount) bool { return m.Name == toolGatewayTokenVolume })
	projected := slices.ContainsFunc(spec.Volumes, func(v corev1.Volume) bool {
		return v.Name == toolGatewayTokenVolume && v.Projected.Sources[0].ServiceAccountToken.Audience == gateway.Audience
	})
	if !named || !mounted || !projected {
		t.Errorf("env named %v, mounted %v, projected %v", named, mounted, projected)
	}
}

func TestAServerThatNamesNoToolGetsNoTokenAndNoAccount(t *testing.T) {
	s := authzServerObject(serverOne)
	s.Spec.Image = "example.test/files:1"
	mr := &MCPServerReconciler{ConfigCache: NewConfigCache()}
	if err := mr.ensureCallerAccount(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	d := mr.buildDeployment(s)
	if _, ok := d.Spec.Template.Labels[labelGatewayCaller]; ok || d.Spec.Template.Spec.ServiceAccountName != "" {
		t.Errorf("template = %+v", d.Spec.Template)
	}
}

func TestWhichServersToolCallsNameAFolder(t *testing.T) {
	workspaceImage := authzServerObject("w")
	workspaceImage.Spec.KubemootImage = kubemootv1alpha1.KubemootImageWorkspaceAccess
	materializer := authzServerObject("m")
	materializer.Annotations = map[string]string{AnnotationNATSConnection: "materializer"}
	scheduling := authzServerObject("s")
	scheduling.Annotations = map[string]string{AnnotationNATSConnection: "scheduled"}
	for name, c := range map[string]struct {
		server *kubemootv1alpha1.MCPServer
		want   bool
	}{
		"the workspace image":      {workspaceImage, true},
		"the materializer profile": {materializer, true},
		"the scheduling profile":   {scheduling, false},
		"a server of neither":      {authzServerObject("x"), false},
	} {
		if got := callsNameAFolder(c.server); got != c.want {
			t.Errorf("%s: got %v", name, got)
		}
	}
}

func TestTheRegistrationSaysWhichServersToolsNameAFolder(t *testing.T) {
	r, _ := authzReconciler(t)
	workspace := authzServerObject("w")
	workspace.Spec.KubemootImage = kubemootv1alpha1.KubemootImageWorkspaceAccess
	payload := r.buildRegistrationPayload(kubemootv1alpha1.ImplementationKubemoot, workspace)
	if payload["workspace"] != true {
		t.Errorf("payload = %v", payload)
	}
	other := r.buildRegistrationPayload(kubemootv1alpha1.ImplementationKubemoot, authzServerObject("x"))
	if _, said := other["workspace"]; said {
		t.Errorf("payload = %v", other)
	}
}
