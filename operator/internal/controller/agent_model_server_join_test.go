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
	"k8s.io/apimachinery/pkg/types"
)

const (
	joinServerName  = "rig0"
	joinModelName   = "joiner"
	joinEndpoint    = "http://rig0.test:8000"
	joinLegacy      = "legacy"
	joinBound       = "bound"
	envQuarkusPort  = "QUARKUS_HTTP_PORT"
	envAgentNATSURL = "KUBEMOOT_NATS_URL"
)

// addJoiningServer makes a second ready ModelServer with a larger model, the shape of rig0's
// vLLM coming up beside the server the agent was first bound to.
func (g *rolloutRig) addJoiningServer() (*kubemootv1alpha1.ModelServer, *kubemootv1alpha1.Model) {
	g.t.Helper()
	server := &kubemootv1alpha1.ModelServer{
		ObjectMeta: metav1.ObjectMeta{Name: joinServerName, Namespace: testNS1},
		Spec:       kubemootv1alpha1.ModelServerSpec{Type: kubemootv1alpha1.ServerTypeOllama, Endpoint: joinEndpoint},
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

// The model env is a seed: set when the Deployment is created, with the binding's values, and
// kept as it is, for a runtime that does not read the binding yet.
func TestThePodTemplateHoldsTheModelEnvAsASeedSetOnce(t *testing.T) {
	g := newRolloutRig(t, true)
	g.reconcile()
	seed := rolloutEnv(g.deployment())
	if seed[envModelModel] != testModelID || seed[envModelEndpoint] != testProvEndpoint {
		t.Fatalf("a Deployment created with a model gets its env: %v", seed)
	}
	if g.binding()[envModelModel] != testModelID {
		t.Errorf("binding = %v, want the bound model", g.binding())
	}
	g.addJoiningServer()
	g.reconcile()
	for _, name := range []string{envModelModel, envModelEndpoint, envModelServer, envModelCandidatesMulling} {
		if got := rolloutEnv(g.deployment())[name]; got != seed[name] {
			t.Errorf("%s = %q after a server joined, want the seed %q", name, got, seed[name])
		}
	}
}

// A Deployment created while no model is feasible still gets its whole base env. The seed is set
// once, when the first pick appears: a single roll, for an agent that had no model at all. After
// that a server joining or leaving leaves the template alone.
func TestADeploymentWithNoModelGetsItsSeedOnceWhenTheFirstPickAppears(t *testing.T) {
	g := newRolloutRig(t, false)
	g.reconcile()
	env := rolloutEnv(g.deployment())
	if env[envAgentName] != rolloutAgent || env[envPromptFile] == "" {
		t.Fatalf("the base env must be valid without a model: %v", env)
	}
	if _, has := env[envModelModel]; has {
		t.Fatalf("no model server, no model env: %v", env)
	}
	bare := g.templateHash()

	g.setModelReady(true)
	g.reconcile()
	seeded := g.templateHash()
	if seeded == bare {
		t.Fatalf("the first pick must seed the template once")
	}
	seed := rolloutEnv(g.deployment())
	if seed[envModelModel] == "" || seed[envModelEndpoint] == "" {
		t.Fatalf("the seed carries the first pick: %v", seed)
	}

	g.addJoiningServer()
	g.setModelReady(false)
	g.reconcile()

	if got := g.templateHash(); got != seeded {
		t.Errorf("pod template hash changed from %s to %s after the seed was set", seeded, got)
	}
	if g.binding()[envModelModel] == "" {
		t.Errorf("the binding must carry the model: %v", g.binding())
	}
}

// created gates the live picks: a Deployment that exists and holds a model is never reseeded from
// the picks of the servers that exist now.
func TestSeedPicksTakeTheLivePicksOnlyForANewOrModellessDeployment(t *testing.T) {
	live := &modelPick{ModelID: "live", Endpoint: "http://live"}
	held := &appsv1.Deployment{Spec: appsv1.DeploymentSpec{Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{
		Containers: []corev1.Container{{Env: []corev1.EnvVar{
			{Name: envModelModel, Value: "held"}, {Name: envModelEndpoint, Value: "http://held"}}}}}}}}
	bare := &appsv1.Deployment{Spec: appsv1.DeploymentSpec{Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{
		Containers: []corev1.Container{{Env: []corev1.EnvVar{{Name: envAgentName, Value: "a"}}}}}}}}

	if m, _ := seedPicks(held, true, live, nil); m != live {
		t.Errorf("a Deployment being created is seeded from the live picks")
	}
	if m, _ := seedPicks(held, false, live, nil); m == nil || m.ModelID != "held" {
		t.Errorf("an existing Deployment keeps its seed, got %+v", m)
	}
	if m, _ := seedPicks(bare, false, live, nil); m != live {
		t.Errorf("an existing Deployment that never held a model takes the first pick once")
	}
	if m, tr := seedPicks(bare, false, nil, nil); m != nil || tr != nil {
		t.Errorf("no model feasible, no seed")
	}
}

// The template's labels are the agent's own, never the Deployment's labels, which name the servers
// the phases are bound to now.
func TestThePodTemplateLabelsNeverNameAServer(t *testing.T) {
	g := newRolloutRig(t, true)
	g.reconcile()
	g.addJoiningServer()
	g.setModelReady(false)
	g.reconcile()

	d := g.deployment()
	for _, key := range []string{labelMullingServer, labelTriageServer} {
		if _, has := d.Spec.Template.Labels[key]; has {
			t.Errorf("the pod template carries %s: %v", key, d.Spec.Template.Labels)
		}
	}
	if _, has := d.Labels[labelMullingServer]; !has {
		t.Errorf("the Deployment's own labels still name the bound server: %v", d.Labels)
	}
}

// An operator upgrade must roll nothing: the model env stays where it always was in the
// container's env, between the base vars, around the port, and ahead of the placement policy.
func TestTheSeedKeepsTheModelEnvInItsOldPositionsInTheContainerEnv(t *testing.T) {
	g := newRolloutRig(t, true)
	g.reconcile()
	env := g.deployment().Spec.Template.Spec.Containers[0].Env
	order := make([]string, 0, len(env))
	for _, e := range env {
		order = append(order, e.Name)
	}
	index := func(name string) int {
		for i, n := range order {
			if n == name {
				return i
			}
		}
		t.Fatalf("%s is not in the env: %v", name, order)
		return -1
	}
	chain := []string{envPromptFile, envModelModel, envModelEndpoint, envQuarkusPort, envModelServer, envAgentNATSURL}
	for i := 1; i < len(chain); i++ {
		if index(chain[i-1]) >= index(chain[i]) {
			t.Errorf("%s must come before %s: %v", chain[i-1], chain[i], order)
		}
	}
	if index(envModelCandidatesMulling) < index(envAgentNATSURL) {
		t.Errorf("the candidates follow the base env: %v", order)
	}
}

// A sidecar-mode Agent is the same: the contract ConfigMap follows the servers, and the contract
// hash in the pod template does not.
func TestASidecarAgentKeepsItsTemplateWhenAModelServerJoins(t *testing.T) {
	g := newRolloutRig(t, true)
	g.editAgent(func(a *kubemootv1alpha1.Agent) {
		a.Spec.Harness = sidecarAgent().Spec.Harness
		a.Spec.Deployment = nil
	})
	g.reconcile()
	hash, contract := g.templateHash(), g.contract()
	if contract == "" || hash == "" {
		t.Fatalf("setup: the sidecar agent must be built (contract %q)", contract)
	}

	// A server joins and the first one's model goes away: the pick moves to the joined server.
	g.addJoiningServer()
	g.setModelReady(false)
	g.reconcile()

	if got := g.templateHash(); got != hash {
		t.Errorf("pod template hash changed from %s to %s when the servers changed", hash, got)
	}
	if g.contract() == contract {
		t.Errorf("the contract ConfigMap must follow the joined server")
	}
}

func (g *rolloutRig) contract() string {
	g.t.Helper()
	cm := &corev1.ConfigMap{}
	key := types.NamespacedName{Name: rolloutAgent + "-contract", Namespace: testNS1}
	if err := g.cli.Get(context.Background(), key, cm); err != nil {
		return ""
	}
	return cm.Data["contract.yaml"]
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
