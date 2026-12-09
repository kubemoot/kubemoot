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
	"encoding/json"
	"strconv"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	meshcontract "github.com/kubemoot/kubemoot/operator/pkg/mesh"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// The env vars that carry the model choice into a legacy-runtime pod.
const (
	envModelModel     = "KUBEMOOT_MODEL_MODEL"
	envModelEndpoint  = "KUBEMOOT_MODEL_ENDPOINT"
	envTriageModel    = "KUBEMOOT_TRIAGE_MODEL_MODEL_ID"
	envTriageEndpoint = "KUBEMOOT_TRIAGE_MODEL_ENDPOINT"
	envModelServer    = "KUBEMOOT_MODEL_SERVER"
)

// modelBindingEnvVars are the model and endpoint env vars of the two phases, none for a phase
// with no pick.
func modelBindingEnvVars(mulling, triage *modelPick) []corev1.EnvVar {
	var env []corev1.EnvVar
	if mulling != nil {
		env = append(env,
			corev1.EnvVar{Name: envModelModel, Value: mulling.ModelID},
			corev1.EnvVar{Name: envModelEndpoint, Value: mulling.Endpoint})
	}
	if triage != nil {
		env = append(env,
			corev1.EnvVar{Name: envTriageModel, Value: triage.ModelID},
			corev1.EnvVar{Name: envTriageEndpoint, Value: triage.Endpoint})
	}
	return env
}

// modelChoiceEnv is an agent's model choice as the env vars the runtime has always read for it,
// in the three groups the pod's env places them in.
type modelChoiceEnv struct {
	Bound      []corev1.EnvVar // the bound model and endpoint of each phase
	Engine     []corev1.EnvVar // the engine type of the static endpoint
	Candidates []corev1.EnvVar // the ranked candidates and the preferFaster weights
}

// all is every var of the choice, in the order they are written.
func (c modelChoiceEnv) all() []corev1.EnvVar {
	out := append([]corev1.EnvVar(nil), c.Bound...)
	out = append(out, c.Engine...)
	return append(out, c.Candidates...)
}

// modelChoiceEnvVars renders the choice once, for the seed in a pod's env and for the model
// binding in the policy ConfigMap alike: the two cannot name different values. Empty for a nil pick.
func modelChoiceEnvVars(mulling, triage *modelPick) modelChoiceEnv {
	c := modelChoiceEnv{Bound: modelBindingEnvVars(mulling, triage), Candidates: candidateEnvVars(mulling, triage)}
	if t := mulling.engineType(); t != "" {
		c.Engine = []corev1.EnvVar{{Name: envModelServer, Value: t}}
	}
	return c
}

// modelBindingValues is the model binding: the choice by env var name, plus the names of the
// servers the phases are bound to (under their Deployment label keys), which the operator reads
// back as held picks. Empty when the Agent has no pick.
func modelBindingValues(mulling, triage *modelPick) map[string]string {
	values := map[string]string{}
	for _, e := range modelChoiceEnvVars(mulling, triage).all() {
		values[e.Name] = e.Value
	}
	if mulling != nil && mulling.Server != nil {
		values[labelMullingServer] = mulling.Server.Name
	}
	if triage != nil && triage.Server != nil {
		values[labelTriageServer] = triage.Server.Name
	}
	return values
}

// modelBindingData renders the model binding as the JSON the policy ConfigMap carries under
// keyModelBinding, "" when there is no pick. The agent's pod reads it from the mounted file at
// call time, so what servers exist and which models they offer is never part of the pod template:
// a ModelServer joining or leaving updates this file and rolls nothing. Map keys marshal in
// order, so an unchanged choice renders the same bytes.
func modelBindingData(mulling, triage *modelPick) string {
	values := modelBindingValues(mulling, triage)
	if len(values) == 0 {
		return ""
	}
	b, err := json.Marshal(values)
	if err != nil {
		return ""
	}
	return string(b)
}

// seedPicks are the picks whose env the pod is built with. The model env is set once: from the
// current picks while the Deployment is being created, or has never held a model (it was built
// when none was feasible, a single roll when the first pick appears), and otherwise from the picks
// its own env already holds. A ModelServer joining or leaving therefore never changes the template.
func seedPicks(existing *appsv1.Deployment, created bool, mulling, triage *modelPick) (*modelPick, *modelPick) {
	if created {
		return mulling, triage
	}
	if m, t := picksFromDeployment(existing); m != nil || t != nil {
		return m, t
	}
	return mulling, triage
}

// modelSeedEnvVars is the model env a pod's template is built with, for a runtime that does not
// yet read the model binding: the choice of the seed picks.
func modelSeedEnvVars(mulling, triage *modelPick) modelChoiceEnv {
	return modelChoiceEnvVars(mulling, triage)
}

// heldPicks are the models an Agent's workload last ran with, for the reconciles in which no
// model is feasible: models are chosen per call, so the pods keep what they were bound to and
// everything else about the Agent still follows its spec. Both are nil when the Agent never ran
// with a model. A held pick carries what the build reads (ids, endpoints, candidates, the
// server's name), not a live ModelServer. The binding lives in the policy ConfigMap; a
// Deployment an earlier operator built holds it in its env vars, read when the ConfigMap has none.
func (r *AgentReconciler) heldPicks(ctx context.Context, agent *kubemootv1alpha1.Agent) (mulling, triage *modelPick) {
	if usesSidecar(agent) {
		cm := &corev1.ConfigMap{}
		if err := r.Get(ctx, types.NamespacedName{Name: contractConfigMapName(agent), Namespace: agent.Namespace}, cm); err != nil {
			return nil, nil
		}
		return picksFromContract(cm.Data[meshcontract.ContractFile])
	}
	if mulling, triage = r.picksFromPolicyConfigMap(ctx, agent); mulling != nil {
		return mulling, triage
	}
	dep := &appsv1.Deployment{}
	if err := r.Get(ctx, client.ObjectKeyFromObject(agent), dep); err != nil {
		return nil, nil
	}
	return picksFromDeployment(dep)
}

// picksFromPolicyConfigMap reads the picks back from the model binding in the Agent's policy
// ConfigMap; nil when it holds none or an unreadable one.
func (r *AgentReconciler) picksFromPolicyConfigMap(ctx context.Context, agent *kubemootv1alpha1.Agent) (mulling, triage *modelPick) {
	cm := &corev1.ConfigMap{}
	if err := r.Get(ctx, types.NamespacedName{Name: agent.Name + "-policy", Namespace: agent.Namespace}, cm); err != nil {
		return nil, nil
	}
	var values map[string]string
	if json.Unmarshal([]byte(cm.Data[keyModelBinding]), &values) != nil {
		return nil, nil
	}
	return picksFromValues(values, values[labelMullingServer], values[labelTriageServer])
}

// withTriageFallback gives a missing triage pick the mulling one, as a fresh pick does.
func withTriageFallback(mulling, triage *modelPick) (*modelPick, *modelPick) {
	if triage == nil {
		triage = mulling
	}
	return mulling, triage
}

// picksFromDeployment reads the picks back from the model env vars and server labels the
// build wrote.
func picksFromDeployment(dep *appsv1.Deployment) (mulling, triage *modelPick) {
	env := map[string]string{}
	for _, c := range dep.Spec.Template.Spec.Containers {
		for _, e := range c.Env {
			// The first occurrence is the operator's; spec.deployment.env follows it.
			if _, seen := env[e.Name]; !seen {
				env[e.Name] = e.Value
			}
		}
	}
	return picksFromValues(env, dep.Labels[labelMullingServer], dep.Labels[labelTriageServer])
}

// picksFromValues rebuilds the picks from the model values by env name, the servers' names
// given apart.
func picksFromValues(env map[string]string, mullingServer, triageServer string) (mulling, triage *modelPick) {
	mulling = heldPick(env[envModelModel], env[envModelEndpoint], mullingServer,
		env[envModelCandidatesMulling], env[envModelPreferFasterMulling])
	if mulling != nil {
		mulling.EngineType = env[envModelServer]
	}
	triage = heldPick(env[envTriageModel], env[envTriageEndpoint], triageServer,
		env[envModelCandidatesTriage], env[envModelPreferFasterTriage])
	if mulling == nil {
		return nil, nil
	}
	return withTriageFallback(mulling, triage)
}

// heldPick rebuilds one phase's pick, nil when no model id was recorded.
func heldPick(modelID, endpoint, server, candidatesJSON, preferFaster string) *modelPick {
	if modelID == "" {
		return nil
	}
	pick := &modelPick{ModelID: modelID, Endpoint: endpoint}
	if server != "" {
		pick.Server = &kubemootv1alpha1.ModelServer{ObjectMeta: metav1.ObjectMeta{Name: server}}
	}
	if candidatesJSON != "" && json.Unmarshal([]byte(candidatesJSON), &pick.Candidates) != nil {
		return nil // unreadable: hold nothing rather than rebuild a different template
	}
	if n, err := strconv.ParseInt(preferFaster, 10, 32); err == nil && n > 0 {
		pick.PreferFaster = int32(n)
	}
	return pick
}

// picksFromContract reads the picks back from a sidecar Agent's contract.yaml: each alias's
// candidates and its fallback server.
func picksFromContract(data string) (mulling, triage *modelPick) {
	c, err := meshcontract.Parse([]byte(data))
	if err != nil {
		return nil, nil
	}
	mulling = pickFromAlias(c.Models.Aliases[meshcontract.DefaultAlias])
	triage = pickFromAlias(c.Models.Aliases[meshcontract.TriageAlias])
	return withTriageFallback(mulling, triage)
}

// pickFromAlias rebuilds a pick from a contract alias, nil when it names no model.
func pickFromAlias(a meshcontract.Alias) *modelPick {
	if len(a.Candidates) == 0 {
		return nil
	}
	pick := &modelPick{ModelID: a.Candidates[0]}
	for _, name := range a.Candidates {
		pick.Candidates = append(pick.Candidates, modelCandidate{Model: name})
	}
	if f := a.Fallback; f != nil {
		pick.ModelID, pick.Endpoint = f.Model, f.Endpoint
		pick.Server = &kubemootv1alpha1.ModelServer{ObjectMeta: metav1.ObjectMeta{Name: f.Server}}
	}
	return pick
}
