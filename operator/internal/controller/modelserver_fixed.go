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
	"fmt"
	"net/http"
	"sync"
	"time"

	aiv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/internal/engine"
)

const (
	// phaseFixedModelPending is the phase of a server with swappable: false while its
	// fixed model is being made resident, or when that failed.
	phaseFixedModelPending = "FixedModelNotResident"

	// fixedModelRefresh is how often a fixed Ollama server is reconciled, so keep_alive -1
	// is asserted again before a call that carried the server's own keep-alive lets the
	// model expire.
	fixedModelRefresh = time.Minute
)

// residencyLog tracks the work that makes each fixed model resident, by server name: the
// attempt in progress, and the failure of the last one.
type residencyLog struct {
	mu       sync.Mutex
	inFlight map[string]bool
	failures map[string]string
}

// begin marks an attempt on the server started; it is false when one is already running.
func (l *residencyLog) begin(server string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.inFlight[server] {
		return false
	}
	if l.inFlight == nil {
		l.inFlight = map[string]bool{}
	}
	l.inFlight[server] = true
	return true
}

// finish ends the attempt and records its failure, or clears the last one.
func (l *residencyLog) finish(server string, err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.inFlight, server)
	if l.failures == nil {
		l.failures = map[string]string{}
	}
	if err != nil {
		l.failures[server] = err.Error()
		return
	}
	delete(l.failures, server)
}

// state is whether an attempt runs and the failure of the last one.
func (l *residencyLog) state(server string) (bool, string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.inFlight[server], l.failures[server]
}

// forget drops what is known about the server.
func (l *residencyLog) forget(server string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.inFlight, server)
	delete(l.failures, server)
}

// holdFixedModel makes the fixed model of a server with swappable: false resident, and
// never puts it to sleep: it wakes a sleeping vLLM model once, and loads an Ollama model
// with keep_alive -1. The work runs in the background, since a wake or a load takes as
// long as the engine takes. It returns why the server is not ready ("" when it is): the
// work is in progress, or its last attempt failed (and is tried again).
func (r *ModelServerReconciler) holdFixedModel(ctx context.Context, server *aiv1alpha1.ModelServer, httpClient *http.Client, snap engine.Snapshot) string {
	model, err := server.FixedModel()
	if err != nil || model == "" {
		r.residency.forget(server.Name)
		return ""
	}
	adapter, err := r.engines().Adapter(server.Spec.Type, httpClient)
	if err != nil {
		return ""
	}
	// An Ollama model that is loaded still has its keep_alive -1 asserted, without
	// holding the server not ready.
	needed := snap.ModelStates[model] != engine.StateAwake
	if !needed && server.Spec.Type != aiv1alpha1.ServerTypeOllama {
		r.residency.forget(server.Name)
		return ""
	}
	return r.residencyVerdict(ctx, server, adapter, model, needed)
}

// residencyVerdict starts an attempt at making the model resident unless one runs, and
// says why the server is not ready: the attempt is in progress, or the last one failed.
// A model that is already resident holds the server ready.
func (r *ModelServerReconciler) residencyVerdict(ctx context.Context, server *aiv1alpha1.ModelServer, adapter engine.Adapter, model string, needed bool) string {
	running, failure := r.residency.state(server.Name)
	if !running && r.residency.begin(server.Name) {
		r.spawnResidency(ctx, server.Name, adapter, server.EffectiveSpec(), model)
		running = true
	}
	switch {
	case !needed:
		return ""
	case failure != "":
		return fmt.Sprintf("making the fixed model %s resident failed: %s", model, failure)
	case running:
		return fmt.Sprintf("making the fixed model %s resident", model)
	}
	return ""
}

// spawnResidency asks the engine to make model ready, off the reconcile.
func (r *ModelServerReconciler) spawnResidency(ctx context.Context, name string, adapter engine.Adapter, spec aiv1alpha1.ModelServerSpec, model string) {
	work := func() {
		runCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), lifecycleSafetyLimit)
		defer cancel()
		r.residency.finish(name, adapter.Ready(runCtx, spec, model))
	}
	if r.Spawn != nil {
		r.Spawn(work)
		return
	}
	go work()
}

// fixedRefreshAfter is the requeue of a reconcile of a fixed Ollama server, shortened so
// its model's keep-alive is asserted again in time.
func fixedRefreshAfter(server *aiv1alpha1.ModelServer, requeue time.Duration) time.Duration {
	if server.Spec.Type == aiv1alpha1.ServerTypeOllama && !server.Spec.IsSwappable() && requeue > fixedModelRefresh {
		return fixedModelRefresh
	}
	return requeue
}
