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

	ctrl "sigs.k8s.io/controller-runtime"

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

// Backoff between failed attempts at making a fixed model resident: it starts short and
// doubles up to a ceiling, and the server is not ready, with the reason, meanwhile.
const (
	residencyBackoffStart = 5 * time.Second
	residencyBackoffMax   = 2 * time.Minute
	// residencyRequeue is how soon a reconcile looks again while the work runs, so the
	// server turns ready promptly once it is done.
	residencyRequeue = 5 * time.Second
)

// residencyLog tracks the work that makes each fixed model resident, by server name: the
// job running (by generation), and the failure of the last one with its backoff. A
// generation ends when the fixed model changes, so the result of a job of an older
// generation is dropped; a job that still runs is never joined by a second one.
type residencyLog struct {
	mu       sync.Mutex
	now      func() time.Time
	gen      map[string]int
	running  map[string]int
	failures map[string]residencyFailure
}

// residencyFailure is the last failed attempt of a server.
type residencyFailure struct {
	message  string
	attempts int
	retryAt  time.Time
}

func (l *residencyLog) clock() time.Time {
	if l.now != nil {
		return l.now()
	}
	return time.Now()
}

// begin starts an attempt on the server and returns its generation. It is false when a
// job already runs, or the last attempt failed less than its backoff ago. Starting an
// attempt clears the failure message, since it no longer describes what is happening.
func (l *residencyLog) begin(server string) (int, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, busy := l.running[server]; busy {
		return 0, false
	}
	f, failed := l.failures[server]
	if failed && l.clock().Before(f.retryAt) {
		return 0, false
	}
	if l.running == nil {
		l.running = map[string]int{}
	}
	l.running[server] = l.gen[server]
	if failed {
		f.message = ""
		l.failures[server] = f
	}
	return l.gen[server], true
}

// finish ends the attempt of generation gen. A result of an older generation is dropped.
// A failure is recorded with a growing backoff, a success clears the failures.
func (l *residencyLog) finish(server string, gen int, err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.running, server)
	if gen != l.gen[server] {
		return
	}
	if err == nil {
		delete(l.failures, server)
		return
	}
	if l.failures == nil {
		l.failures = map[string]residencyFailure{}
	}
	f := l.failures[server]
	f.attempts++
	f.message = err.Error()
	f.retryAt = l.clock().Add(min(residencyBackoffStart<<(f.attempts-1), residencyBackoffMax))
	l.failures[server] = f
}

// state is whether a job runs and the failure message of the last attempt.
func (l *residencyLog) state(server string) (bool, string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	_, busy := l.running[server]
	return busy, l.failures[server].message
}

// forget ends the generation: what is known about the server's failures is dropped, and
// a job that still runs is left to finish (its result is dropped), never joined by a
// second one.
func (l *residencyLog) forget(server string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.gen == nil {
		l.gen = map[string]int{}
	}
	l.gen[server]++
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
	// The server is not ready while the fixed model is not resident. The work also runs, with
	// the server ready, for an Ollama model that is loaded (its keep_alive -1 is asserted
	// again) and for a vLLM server where another model is still awake: the first wake after
	// a server became fixed puts those to sleep, and nothing else would when the fixed model
	// is already awake.
	needed := snap.ModelStates[model] != engine.StateAwake
	if !needed && server.Spec.Type != aiv1alpha1.ServerTypeOllama && !otherModelAwake(snap, model) {
		r.residency.forget(server.Name)
		return ""
	}
	return r.residencyVerdict(ctx, server, adapter, model, needed)
}

// otherModelAwake reports whether a model other than the fixed one is awake and so holds
// accelerator memory the fixed server must give up.
func otherModelAwake(snap engine.Snapshot, fixed string) bool {
	for name, state := range snap.ModelStates {
		if !aiv1alpha1.SameModel(name, fixed) && (state == engine.StateAwake || state == engine.StateDraining) {
			return true
		}
	}
	return false
}

// residencyVerdict starts an attempt at making the model resident unless one runs, and
// says why the server is not ready: the attempt is in progress, or the last one failed.
// A model that is already resident holds the server ready.
func (r *ModelServerReconciler) residencyVerdict(ctx context.Context, server *aiv1alpha1.ModelServer, adapter engine.Adapter, model string, needed bool) string {
	gen, started := r.residency.begin(server.Name)
	if started {
		r.spawnResidency(ctx, server.Name, gen, adapter, server.EffectiveSpec(), model)
	}
	running, failure := r.residency.state(server.Name)
	running = running || started // the probe that found it not resident is older than the work
	switch {
	case !needed:
		return ""
	case running:
		return fmt.Sprintf("making the fixed model %s resident", model)
	case failure != "":
		return fmt.Sprintf("making the fixed model %s resident failed: %s", model, failure)
	}
	return ""
}

// spawnResidency asks the engine to make model ready, off the reconcile, on the server's
// turn: the lifecycle server serves wake and sleep requests of the same accelerator, and
// two must not interleave.
func (r *ModelServerReconciler) spawnResidency(ctx context.Context, name string, gen int, adapter engine.Adapter, spec aiv1alpha1.ModelServerSpec, model string) {
	work := func() {
		runCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), lifecycleSafetyLimit)
		defer cancel()
		release, err := lifecycleTurns.lock(runCtx, name)
		if err == nil {
			err = adapter.Ready(runCtx, spec, model)
			release()
		}
		r.residency.finish(name, gen, err)
	}
	if r.Spawn != nil {
		r.Spawn(work)
		return
	}
	go work()
}

// pendingFixedModel is the status of a server whose fixed model is being made resident:
// not ready, looked at again soon.
func (r *ModelServerReconciler) pendingFixedModel(ctx context.Context, server *aiv1alpha1.ModelServer, message string) (ctrl.Result, error) {
	result, err := r.updateStatus(ctx, server, false, phaseFixedModelPending, message)
	if err == nil && (result.RequeueAfter == 0 || result.RequeueAfter > residencyRequeue) {
		result.RequeueAfter = residencyRequeue
	}
	return result, err
}

// fixedRefreshAfter is the requeue of a reconcile of a fixed Ollama server, shortened so
// its model's keep-alive is asserted again in time.
func fixedRefreshAfter(server *aiv1alpha1.ModelServer, requeue time.Duration) time.Duration {
	if server.Spec.Type == aiv1alpha1.ServerTypeOllama && !server.Spec.IsSwappable() && requeue > fixedModelRefresh {
		return fixedModelRefresh
	}
	return requeue
}

// restrictToFixedModel leaves only the fixed model in what a server with swappable: false
// publishes about its models, so a reader that does not know fixedModel (an older runtime)
// still sees one model there and places nothing else on it. It restricts what is offered,
// not memory: the footprint of another model that is still awake stays in
// loadedModelFootprintsMiB until the model is asleep, since it still holds the accelerator.
func restrictToFixedModel(state *ServerState) {
	fixed := state.FixedModel
	if fixed == "" {
		return
	}
	held := awakeOthers(state, fixed)
	state.LoadedModels = keepFixed(state.LoadedModels, fixed)
	state.ModelEndpoints = keepFixedKey(state.ModelEndpoints, fixed)
	state.LoadedModelFootprintsMiB = keepFootprints(state.LoadedModelFootprintsMiB, fixed, held)
	state.AvailableModelFootprintsMiB = keepFixedKey(state.AvailableModelFootprintsMiB, fixed)
	state.LoadedModelContextLengths = keepFixedKey(state.LoadedModelContextLengths, fixed)
	state.ModelSpeeds = keepFixedKey(state.ModelSpeeds, fixed)
	state.ModelBuilds = keepFixedKey(state.ModelBuilds, fixed)
	state.ModelServing = keepFixedKey(state.ModelServing, fixed)
	state.ModelStates = keepFixedKey(state.ModelStates, fixed)
	state.SwitchCostMs = keepFixedKey(state.SwitchCostMs, fixed)
}

// awakeOthers is the models other than the fixed one that the state reports awake or draining.
func awakeOthers(state *ServerState, fixed string) map[string]bool {
	held := map[string]bool{}
	for name, st := range state.ModelStates {
		if !aiv1alpha1.SameModel(name, fixed) && (st == string(engine.StateAwake) || st == string(engine.StateDraining)) {
			held[name] = true
		}
	}
	return held
}

// keepFootprints keeps the fixed model's footprint and those of the models still held awake.
func keepFootprints(m map[string]int64, fixed string, held map[string]bool) map[string]int64 {
	out := keepFixedKey(m, fixed)
	for name, v := range m {
		if held[name] {
			if out == nil {
				out = map[string]int64{}
			}
			out[name] = v
		}
	}
	return out
}

func keepFixed(models []string, fixed string) []string {
	var out []string
	for _, m := range models {
		if aiv1alpha1.SameModel(m, fixed) {
			out = append(out, m)
		}
	}
	return out
}

func keepFixedKey[T any](m map[string]T, fixed string) map[string]T {
	if m == nil {
		return nil
	}
	out := map[string]T{}
	for k, v := range m {
		if aiv1alpha1.SameModel(k, fixed) {
			out[k] = v
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
