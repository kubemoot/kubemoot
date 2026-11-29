/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package controller

import (
	"strings"
	"testing"

	aiv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// fixedCatalogServer is a vLLM server of the given models with swappable: false.
func fixedCatalogServer(pinned string, models ...string) *aiv1alpha1.ModelServer {
	entries := make([]aiv1alpha1.CatalogModel, 0, len(models))
	for _, m := range models {
		entries = append(entries, catEntryOf(m, "8b"))
	}
	p := opServer("fixed-vllm", aiv1alpha1.ServerTypeVLLM, entries...)
	off := false
	p.Spec.Swappable = &off
	p.Spec.PinnedModel = pinned
	return p
}

func candidateNames(p *aiv1alpha1.ModelServer) []string {
	candidates := serverCandidates(p)
	out := make([]string, 0, len(candidates))
	for _, m := range candidates {
		out = append(out, m.Spec.Model)
	}
	return out
}

func TestOnlyThePinnedModelOfAFixedServerIsACandidate(t *testing.T) {
	p := fixedCatalogServer(selModel30, selModel8, selModel30)
	got := candidateNames(p)
	if len(got) != 1 || got[0] != selModel30 {
		t.Errorf("candidates = %v, want only %s", got, selModel30)
	}
}

func TestTheOnlyModelOfAFixedServerIsACandidateWithNoPin(t *testing.T) {
	got := candidateNames(fixedCatalogServer("", selModel8))
	if len(got) != 1 || got[0] != selModel8 {
		t.Errorf("candidates = %v", got)
	}
}

func TestAFixedServerWithAnUnsettledModelOffersNoCandidate(t *testing.T) {
	if got := candidateNames(fixedCatalogServer("", selModel8, selModel30)); len(got) != 0 {
		t.Errorf("several models and no pin: candidates = %v", got)
	}
	if got := candidateNames(fixedCatalogServer("nope", selModel8, selModel30)); len(got) != 0 {
		t.Errorf("an unknown pin: candidates = %v", got)
	}
}

func TestASwappableServerOffersEveryPresentModel(t *testing.T) {
	p := fixedCatalogServer("", selModel8, selModel30)
	p.Spec.Swappable = nil
	if got := candidateNames(p); len(got) != 2 {
		t.Errorf("candidates = %v, want both", got)
	}
	on := true
	p.Spec.Swappable = &on
	if got := candidateNames(p); len(got) != 2 {
		t.Errorf("swappable: true, candidates = %v, want both", got)
	}
}

func TestTurningSwappableOffNarrowsTheCandidatesAndOnWidensThem(t *testing.T) {
	p := fixedCatalogServer(selModel8, selModel8, selModel30)
	if got := candidateNames(p); len(got) != 1 {
		t.Fatalf("fixed: candidates = %v", got)
	}
	p.Spec.Swappable = nil
	p.Spec.PinnedModel = ""
	if got := candidateNames(p); len(got) != 2 {
		t.Errorf("swappable again: candidates = %v", got)
	}
}

func TestStatePublishesTheFixedModel(t *testing.T) {
	state := buildServerState(fixedCatalogServer(selModel30, selModel8, selModel30))
	if state.FixedModel != selModel30 {
		t.Errorf("FixedModel = %q", state.FixedModel)
	}
	swappable := fixedCatalogServer("", selModel8, selModel30)
	swappable.Spec.Swappable = nil
	if got := buildServerState(swappable).FixedModel; got != "" {
		t.Errorf("a swappable server publishes no fixed model, got %q", got)
	}
}

func TestStateOfAnUnsettledFixedServerIsNotReady(t *testing.T) {
	p := fixedCatalogServer("", selModel8, selModel30)
	state := buildServerState(p)
	if state.Ready || state.FixedModel != "" {
		t.Errorf("an unsettled fixed server must not be placed on: %+v", state)
	}
}

func TestAReadyFixedServerWithoutASettledModelReportsWhy(t *testing.T) {
	ready, phase, message := settleFixedModel(fixedCatalogServer("", selModel8, selModel30), true, phaseReady, "ok")
	if ready || phase != "InvalidPinnedModel" || !strings.Contains(message, aiv1alpha1.PinnedModelRequiredMessage) {
		t.Errorf("got %v %q %q", ready, phase, message)
	}
	ready, phase, _ = settleFixedModel(fixedCatalogServer(selModel8, selModel8, selModel30), true, phaseReady, "ok")
	if !ready || phase != phaseReady {
		t.Errorf("a settled server stays ready: %v %q", ready, phase)
	}
	ready, phase, message = settleFixedModel(fixedCatalogServer("", selModel8, selModel30), false, phaseFailed, "unreachable")
	if ready || phase != phaseFailed || message != "unreachable" {
		t.Errorf("a failure keeps its own reason: %v %q %q", ready, phase, message)
	}
}
