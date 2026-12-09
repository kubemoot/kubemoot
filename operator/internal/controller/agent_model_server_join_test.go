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
	"testing"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	joinServerName = "rig0"
	joinModelName  = "joiner"
	joinEndpoint   = "http://rig0.test:8000"
	joinLegacy     = "legacy"
	joinBound      = "bound"
)

// addJoiningServer makes a second ready ModelServer with a larger model, the shape of rig0's
// vLLM coming up beside the server the agent was first bound to.
func (g *rolloutRig) addJoiningServer() (*kubemootv1alpha1.ModelServer, *kubemootv1alpha1.Model) {
	g.t.Helper()
	server := &kubemootv1alpha1.ModelServer{
		ObjectMeta: metav1.ObjectMeta{Name: joinServerName, Namespace: testNS1},
		Spec:       kubemootv1alpha1.ModelServerSpec{Type: kubemootv1alpha1.ServerTypeVLLM, Endpoint: joinEndpoint},
		Status:     kubemootv1alpha1.ModelServerStatus{Ready: true},
	}
	model := &kubemootv1alpha1.Model{
		ObjectMeta: metav1.ObjectMeta{Name: joinModelName, Namespace: testNS1},
		Spec:       kubemootv1alpha1.ModelSpec{Model: testModel32B, ServerRef: joinServerName},
		Status:     kubemootv1alpha1.ModelStatus{Ready: true},
	}
	ctx := context.Background()
	if err := g.cli.Create(ctx, server); err != nil {
		g.t.Fatal(err)
	}
	if err := g.cli.Create(ctx, model); err != nil {
		g.t.Fatal(err)
	}
	return server, model
}

func (g *rolloutRig) templateHash() string {
	g.t.Helper()
	return computeDeploymentHash(g.deployment())
}

// A ModelServer becoming ready never changes the agent's pod template: the Deployment is not
// restarted (the server labels on the Deployment itself are not part of the template). The agent's model binding follows the new server in the policy
// ConfigMap, which the pod reads at call time.
func TestAModelServerJoiningLeavesThePodTemplateAlone(t *testing.T) {
	g := newRolloutRig(t, true)
	g.reconcile()
	before, hashBefore, boundBefore := g.deployment(), g.templateHash(), g.binding()

	server, model := g.addJoiningServer()
	g.reconcile()

	after := g.deployment()
	if got := g.templateHash(); got != hashBefore {
		t.Errorf("pod template hash changed from %s to %s when a ModelServer joined", hashBefore, got)
	}
	if !reflect.DeepEqual(after.Spec.Template, before.Spec.Template) {
		t.Errorf("pod template changed when a ModelServer joined")
	}
	boundAfter := g.binding()
	if reflect.DeepEqual(boundAfter, boundBefore) {
		t.Errorf("the binding must follow the joined server, still %v", boundAfter)
	}

	if err := g.cli.Delete(context.Background(), model); err != nil {
		t.Fatal(err)
	}
	if err := g.cli.Delete(context.Background(), server); err != nil {
		t.Fatal(err)
	}
	g.reconcile()
	if got := g.templateHash(); got != hashBefore {
		t.Errorf("pod template hash changed to %s when the ModelServer left", got)
	}
	if got := g.binding(); !reflect.DeepEqual(got, boundBefore) {
		t.Errorf("binding = %v after the server left, want %v", got, boundBefore)
	}
}

// The pod template holds none of the values that follow the servers: the model, endpoint,
// engine type, candidates and preferFaster all reach the pod through the binding.
func TestThePodTemplateCarriesNoModelValues(t *testing.T) {
	g := newRolloutRig(t, true)
	g.reconcile()
	env := rolloutEnv(g.deployment())
	for _, name := range []string{envModelModel, envModelEndpoint, envTriageModel, envTriageEndpoint, envModelServer,
		envModelCandidatesMulling, envModelCandidatesTriage, envModelPreferFasterMulling, envModelPreferFasterTriage} {
		if v, has := env[name]; has {
			t.Errorf("pod env holds %s = %q", name, v)
		}
	}
	if g.binding()[envModelModel] != testModelID {
		t.Errorf("binding = %v, want the bound model", g.binding())
	}
}

// A pod an earlier operator built holds the model in its env; with no binding yet, a held pick
// reads it from there, and once the binding exists it wins.
func TestHeldPicksReadTheBindingThenTheLegacyDeployment(t *testing.T) {
	g := newRolloutRig(t, true)
	ctx := context.Background()
	legacy := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: rolloutAgent, Namespace: testNS1},
		Spec: appsv1.DeploymentSpec{Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{
			Containers: []corev1.Container{{Name: "c", Env: []corev1.EnvVar{
				{Name: envModelModel, Value: joinLegacy}, {Name: envModelEndpoint, Value: "http://legacy"}}}}}}},
	}
	if err := g.cli.Create(ctx, legacy); err != nil {
		t.Fatal(err)
	}
	g.assertHeld(joinLegacy)

	cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: rolloutAgent + "-policy", Namespace: testNS1},
		Data: map[string]string{keyModelBinding: modelBindingData(&modelPick{ModelID: joinBound, Endpoint: "http://bound"}, nil)}}
	if err := g.cli.Create(ctx, cm); err != nil {
		t.Fatal(err)
	}
	g.assertHeld(joinBound)

	cm.Data[keyModelBinding] = "{not json"
	if err := g.cli.Update(ctx, cm); err != nil {
		t.Fatal(err)
	}
	g.assertHeld(joinLegacy) // an unreadable binding falls back to the Deployment
}

func (g *rolloutRig) assertHeld(model string) {
	g.t.Helper()
	if m, _ := g.r.heldPicks(context.Background(), g.agent()); m == nil || m.ModelID != model {
		g.t.Fatalf("held pick = %+v, want %s", m, model)
	}
}
