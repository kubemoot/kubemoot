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
	"testing"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// An asleep Agent keeps its Deployment at zero replicas, and waking it brings the one replica back, without the Agent
// or its Deployment being deleted.
func TestAsleepAgentScalesToZeroAndBack(t *testing.T) {
	r, agent := replicasFixture(t, nil, "", 1)
	if got := *deploymentFor(r, agent).Spec.Replicas; got != 1 {
		t.Fatalf("awake: replicas %d, want 1", got)
	}
	agent.Spec.Asleep = true
	if got := *deploymentFor(r, agent).Spec.Replicas; got != 0 {
		t.Errorf("asleep: replicas %d, want 0", got)
	}
	agent.Spec.Asleep = false
	if got := *deploymentFor(r, agent).Spec.Replicas; got != 1 {
		t.Errorf("woken: replicas %d, want 1", got)
	}
}

// An asleep Agent reports Asleep and not Ready; a woken one reports Running again.
func TestAsleepAgentReportsAsleepNotReady(t *testing.T) {
	r, agent := replicasFixture(t, nil, "", 1)
	pick := &modelPick{ModelID: testModelID, Endpoint: testOllamaURL, Server: &kubemootv1alpha1.ModelServer{}}
	agent.Spec.Asleep = true
	if err := r.refreshStatus(context.Background(), agent, pick, pick); err != nil {
		t.Fatalf("refresh: %v", err)
	}
	if agent.Status.Phase != phaseAsleep || agent.Status.Ready {
		t.Errorf("asleep: phase %q ready %v", agent.Status.Phase, agent.Status.Ready)
	}
	agent.Spec.Asleep = false
	if err := r.refreshStatus(context.Background(), agent, pick, pick); err != nil {
		t.Fatalf("refresh: %v", err)
	}
	if agent.Status.Phase != "Running" || !agent.Status.Ready {
		t.Errorf("woken: phase %q ready %v", agent.Status.Phase, agent.Status.Ready)
	}
}
