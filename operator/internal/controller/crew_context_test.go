/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package controller

import (
	"errors"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// fakeHeartbeats serves heartbeats by "<bucket>/<key>".
type fakeHeartbeats struct {
	values map[string][]byte
	err    error
}

func (f fakeHeartbeats) GetKVValue(bucket, key string) ([]byte, error) {
	return f.values[bucket+"/"+key], f.err
}

const (
	ctxBucket   = "kubemoot_agent_state_pilot"
	ctxCoordKey = ctxBucket + "/team-a.coordinator"
	ctxK8sKey   = ctxBucket + "/team-a.k8s"
)

const coordinatorBeat = `{"agent":"coordinator","timestamp":"t","nats":true,"ollama":true,"model":"m","intervalSeconds":60,
 "context":{"promptChars":3000,"toolChars":0,"tools":0}}`

const k8sBeat = `{"agent":"k8s","timestamp":"t","nats":true,"ollama":true,"model":"m","intervalSeconds":60,
 "context":{"promptChars":2000,"toolChars":15000,"tools":9,"models":[
  {"name":"qwen","lastPromptTokens":5200,"avgPromptTokens":5000,"samples":4},
  {"name":"llama","lastPromptTokens":4000,"avgPromptTokens":4000,"samples":1}]}}`

const oldAgentBeat = `{"agent":"old","timestamp":"t","nats":true,"ollama":true,"model":"m","intervalSeconds":60}`

func contextTestCrew() *kubemootv1alpha1.Crew {
	return &kubemootv1alpha1.Crew{ObjectMeta: metav1.ObjectMeta{Name: selCrew, Namespace: testNamespaceA}}
}

func contextTestAgents(names ...string) []kubemootv1alpha1.Agent {
	out := make([]kubemootv1alpha1.Agent, 0, len(names))
	for _, n := range names {
		out = append(out, kubemootv1alpha1.Agent{ObjectMeta: metav1.ObjectMeta{Name: n, Namespace: "team-a"}})
	}
	return out
}

func assertK8sContext(t *testing.T, crew *kubemootv1alpha1.Crew) {
	t.Helper()
	if len(crew.Status.Agents) != 2 || crew.Status.Agents[0].Name != coordinatorAgentName {
		t.Fatalf("agents = %+v, want coordinator then k8s", crew.Status.Agents)
	}
	k8s := crew.Status.Agents[1].Context
	if k8s == nil || k8s.PromptChars != 2000 || k8s.ToolChars != 15000 || k8s.Tools != 9 {
		t.Fatalf("k8s context = %+v", k8s)
	}
	assertK8sModels(t, k8s.Models)
}

func assertK8sModels(t *testing.T, models []kubemootv1alpha1.ModelContextStatus) {
	t.Helper()
	k8s := struct {
		Models []kubemootv1alpha1.ModelContextStatus
	}{models}
	if len(k8s.Models) != 2 || k8s.Models[0].Name != "llama" || k8s.Models[1].AvgPromptTokens != 5000 || k8s.Models[1].Samples != 4 {
		t.Errorf("k8s models = %+v", k8s.Models)
	}
}

func TestReconcileContextFillsAgentsAndSums(t *testing.T) {
	r := &CrewReconciler{heartbeats: fakeHeartbeats{values: map[string][]byte{
		ctxCoordKey: []byte(coordinatorBeat), ctxK8sKey: []byte(k8sBeat),
	}}}
	crew := contextTestCrew()
	r.reconcileContext(crew, contextTestAgents("k8s", coordinatorAgentName))

	assertK8sContext(t, crew)
	want := kubemootv1alpha1.CrewContextStatus{PromptChars: 5000, ToolChars: 15000, ReportingAgents: 2}
	if crew.Status.Context == nil || *crew.Status.Context != want {
		t.Errorf("crew context = %+v, want %+v", crew.Status.Context, want)
	}
}

func TestReconcileContextClaimsNothingForAnAgentThatDidNotReport(t *testing.T) {
	r := &CrewReconciler{heartbeats: fakeHeartbeats{values: map[string][]byte{
		ctxCoordKey:               []byte(coordinatorBeat),
		ctxBucket + "/team-a.old": []byte(oldAgentBeat),
		ctxBucket + "/team-a.bad": []byte("{not json"),
	}}}
	crew := contextTestCrew()
	r.reconcileContext(crew, contextTestAgents(coordinatorAgentName, "old", "bad", "never"))

	for _, a := range crew.Status.Agents {
		if a.Name != coordinatorAgentName && a.Context != nil {
			t.Errorf("agent %s has a context it never reported: %+v", a.Name, a.Context)
		}
	}
	if len(crew.Status.Agents) != 4 {
		t.Errorf("every agent is listed by name, got %+v", crew.Status.Agents)
	}
	if c := crew.Status.Context; c == nil || c.ReportingAgents != 1 || c.PromptChars != 3000 {
		t.Errorf("the sums cover only the reporting agent, got %+v", c)
	}
}

func TestReconcileContextHasNoCrewContextWhenNoAgentReported(t *testing.T) {
	r := &CrewReconciler{heartbeats: fakeHeartbeats{values: map[string][]byte{ctxBucket + "/team-a.old": []byte(oldAgentBeat)}}}
	crew := contextTestCrew()
	crew.Status.Context = &kubemootv1alpha1.CrewContextStatus{PromptChars: 9, ReportingAgents: 1}
	r.reconcileContext(crew, contextTestAgents("old"))
	if crew.Status.Context != nil {
		t.Errorf("a stale sum survived: %+v", crew.Status.Context)
	}
}

func TestReconcileContextReadErrorKeepsWhatWasObserved(t *testing.T) {
	good := &CrewReconciler{heartbeats: fakeHeartbeats{values: map[string][]byte{ctxCoordKey: []byte(coordinatorBeat)}}}
	crew := contextTestCrew()
	good.reconcileContext(crew, contextTestAgents("coordinator", "other"))

	down := &CrewReconciler{heartbeats: fakeHeartbeats{err: errors.New("bus down")}}
	down.reconcileContext(crew, contextTestAgents("coordinator", "other"))
	if crew.Status.Agents[0].Context == nil || crew.Status.Agents[0].Context.PromptChars != 3000 {
		t.Errorf("a failed read dropped the last observation: %+v", crew.Status.Agents[0])
	}
	if crew.Status.Agents[1].Context != nil {
		t.Errorf("an agent never observed must stay without context: %+v", crew.Status.Agents[1])
	}
	if crew.Status.Context == nil || crew.Status.Context.ReportingAgents != 1 {
		t.Errorf("the sums follow the kept observation: %+v", crew.Status.Context)
	}
}

func TestReconcileContextWithoutNATSClearsTheFields(t *testing.T) {
	r := &CrewReconciler{}
	crew := contextTestCrew()
	crew.Status.Agents = []kubemootv1alpha1.CrewAgentStatus{{Name: "x"}}
	r.reconcileContext(crew, contextTestAgents("x"))
	if crew.Status.Agents != nil || crew.Status.Context != nil {
		t.Errorf("without a bus nothing is observed: %+v", crew.Status)
	}
}
