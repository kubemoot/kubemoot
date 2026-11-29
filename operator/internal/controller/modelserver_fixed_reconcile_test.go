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
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	aiv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/internal/engine"
)

// sleepyVLLM is a vLLM server, asleep at start, with sleep mode that records every POST. A wake can be made to fail.
type sleepyVLLM struct {
	*httptest.Server
	mu       sync.Mutex
	asleep   bool
	wakeFail bool
	posts    []string
}

func newSleepyVLLM(t *testing.T) *sleepyVLLM {
	t.Helper()
	return newVLLMAt(t, vllmModel14, true)
}

// newVLLMAt is a sleepyVLLM serving model, asleep or awake at start.
func newVLLMAt(t *testing.T, model string, asleep bool) *sleepyVLLM {
	t.Helper()
	f := &sleepyVLLM{asleep: asleep}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		switch {
		case r.Method == http.MethodPost:
			f.post(w, r)
		case r.URL.Path == "/v1/models":
			_, _ = fmt.Fprintf(w, `{"data":[{"id":%q}]}`, model)
		case r.URL.Path == sleepingPath:
			_, _ = fmt.Fprintf(w, `{"is_sleeping":%t}`, f.asleep)
		case r.URL.Path == "/metrics":
			_, _ = io.WriteString(w, vllmMetrics(0, 0, 0))
		case r.URL.Path != "/health":
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.Close)
	return f
}

const (
	sleepingPath = "/is_sleeping"
	wakePath     = "/wake_up"
	sleepPath    = "/sleep"
)

// post handles a POST: a wake or a sleep is recorded and applied; anything else (the
// catalog's kind probe) is not found.
func (f *sleepyVLLM) post(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != wakePath && r.URL.Path != sleepPath {
		http.NotFound(w, r)
		return
	}
	f.posts = append(f.posts, r.URL.Path)
	if r.URL.Path == wakePath && f.wakeFail {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	f.asleep = r.URL.Path == sleepPath
}

func (f *sleepyVLLM) posted() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.posts...)
}

// inlineReconciler reconciles p on a fake client, with the residency work run inline.
// testClock is the time the residency log of an inline reconciler reads; a test moves it.
var testClock = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

func inlineReconciler(t *testing.T, p *aiv1alpha1.ModelServer) (*ModelServerReconciler, types.NamespacedName, client.Client) {
	t.Helper()
	scheme := agentReconcileScheme(t)
	cli := fake.NewClientBuilder().WithScheme(scheme).WithObjects(p).WithStatusSubresource(p).Build()
	r := &ModelServerReconciler{Client: cli, Scheme: scheme, ConfigCache: NewConfigCache(), Spawn: func(f func()) { f() }}
	r.residency.now = func() time.Time { return testClock }
	return r, types.NamespacedName{Name: p.Name, Namespace: p.Namespace}, cli
}

func reconcileOnce(t *testing.T, r *ModelServerReconciler, key types.NamespacedName, cli client.Client) *aiv1alpha1.ModelServer {
	t.Helper()
	if _, err := r.Reconcile(context.Background(), ctrl.Request{NamespacedName: key}); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	got := &aiv1alpha1.ModelServer{}
	if err := cli.Get(context.Background(), key, got); err != nil {
		t.Fatal(err)
	}
	return got
}

func fixedVLLMOf(endpoint string) *aiv1alpha1.ModelServer {
	p := vllmServer(server(vllmModel14, endpoint))
	off := false
	p.Spec.Swappable = &off
	return p
}

func TestAFixedVLLMModelFoundAsleepIsWokenOnceAndThenLeftAwake(t *testing.T) {
	v := newSleepyVLLM(t)
	r, key, cli := inlineReconciler(t, fixedVLLMOf(v.URL))

	first := reconcileOnce(t, r, key, cli)
	if first.Status.Ready || first.Status.Phase != phaseFixedModelPending {
		t.Errorf("not ready while the wake is in progress: ready %v phase %q", first.Status.Ready, first.Status.Phase)
	}
	second := reconcileOnce(t, r, key, cli)
	if !second.Status.Ready {
		t.Errorf("ready once it is awake: %q %q", second.Status.Phase, second.Status.Message)
	}
	reconcileOnce(t, r, key, cli)
	if got := v.posted(); len(got) != 1 || got[0] != wakePath {
		t.Errorf("posts = %v, want one wake_up and no sleep", got)
	}
}

func TestAFixedVLLMModelThatCannotBeWokenStaysNotReadyWithTheReason(t *testing.T) {
	v := newSleepyVLLM(t)
	v.wakeFail = true
	r, key, cli := inlineReconciler(t, fixedVLLMOf(v.URL))

	reconcileOnce(t, r, key, cli)
	failed := reconcileOnce(t, r, key, cli)
	if failed.Status.Ready || !strings.Contains(failed.Status.Message, "failed") {
		t.Errorf("ready %v message %q", failed.Status.Ready, failed.Status.Message)
	}
	v.mu.Lock()
	v.wakeFail = false
	v.mu.Unlock()
	if inBackoff := reconcileOnce(t, r, key, cli); inBackoff.Status.Ready || len(v.posted()) != 1 {
		t.Errorf("no retry inside the backoff: ready %v posts %v", inBackoff.Status.Ready, v.posted())
	}
	testClock = testClock.Add(residencyBackoffStart)
	reconcileOnce(t, r, key, cli)
	if got := reconcileOnce(t, r, key, cli); !got.Status.Ready {
		t.Errorf("a later attempt that works makes it ready: %q", got.Status.Message)
	}
}

func TestASwappableVLLMModelFoundAsleepIsNotWokenByTheReconcile(t *testing.T) {
	v := newSleepyVLLM(t)
	r, key, cli := inlineReconciler(t, vllmServer(server(vllmModel14, v.URL)))
	if got := reconcileOnce(t, r, key, cli); !got.Status.Ready {
		t.Errorf("a swappable server with a sleeping model is ready: %q", got.Status.Message)
	}
	if len(v.posted()) != 0 {
		t.Errorf("posts = %v", v.posted())
	}
}

func TestTurningSwappableOffWakesTheSleepingModelOnce(t *testing.T) {
	v := newSleepyVLLM(t)
	p := vllmServer(server(vllmModel14, v.URL))
	r, key, cli := inlineReconciler(t, p)
	reconcileOnce(t, r, key, cli)
	if len(v.posted()) != 0 {
		t.Fatalf("swappable: posts = %v", v.posted())
	}
	cur := &aiv1alpha1.ModelServer{}
	if err := cli.Get(context.Background(), key, cur); err != nil {
		t.Fatal(err)
	}
	off := false
	cur.Spec.Swappable = &off
	if err := cli.Update(context.Background(), cur); err != nil {
		t.Fatal(err)
	}
	reconcileOnce(t, r, key, cli)
	reconcileOnce(t, r, key, cli)
	if got := v.posted(); len(got) != 1 || got[0] != wakePath {
		t.Errorf("posts = %v, want one wake_up", got)
	}
}

// recordingOllama answers the generate endpoint and records its bodies.
func recordingOllama(t *testing.T) (*httptest.Server, func() []map[string]any) {
	t.Helper()
	var mu sync.Mutex
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		mu.Lock()
		bodies = append(bodies, body)
		mu.Unlock()
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)
	return srv, func() []map[string]any {
		mu.Lock()
		defer mu.Unlock()
		return append([]map[string]any(nil), bodies...)
	}
}

func fixedOllamaOf(endpoint string) *aiv1alpha1.ModelServer {
	off := false
	return &aiv1alpha1.ModelServer{
		ObjectMeta: namedServer("fixed-ollama", aiv1alpha1.ServerTypeOllama).ObjectMeta,
		Spec: aiv1alpha1.ModelServerSpec{
			Type: aiv1alpha1.ServerTypeOllama, Endpoint: endpoint, Swappable: &off, PinnedModel: vllmModel14,
		},
	}
}

func TestAFixedOllamaModelIsLoadedWithKeepAliveMinusOne(t *testing.T) {
	srv, bodies := recordingOllama(t)
	p := fixedOllamaOf(srv.URL)
	r, _, _ := inlineReconciler(t, p)
	snap := engine.Snapshot{ModelStates: map[string]engine.ModelState{vllmModel14: engine.StateAvailable}}

	pending := r.holdFixedModel(context.Background(), p, srv.Client(), snap)
	got := bodies()
	if len(got) != 1 || got[0]["model"] != vllmModel14 || got[0]["keep_alive"] != float64(-1) {
		t.Errorf("generate bodies = %v", got)
	}
	if pending == "" {
		t.Error("the server is not ready while its model is not yet loaded")
	}
}

func TestALoadedFixedOllamaModelHasItsKeepAliveAssertedAndStaysReady(t *testing.T) {
	srv, bodies := recordingOllama(t)
	p := fixedOllamaOf(srv.URL)
	r, _, _ := inlineReconciler(t, p)
	snap := engine.Snapshot{ModelStates: map[string]engine.ModelState{vllmModel14: engine.StateAwake}}
	if pending := r.holdFixedModel(context.Background(), p, srv.Client(), snap); pending != "" {
		t.Errorf("a loaded model keeps the server ready: %q", pending)
	}
	if got := bodies(); len(got) != 1 || got[0]["keep_alive"] != float64(-1) {
		t.Errorf("generate bodies = %v", got)
	}
}

func TestASwappableOllamaServerIsNeverGivenAKeepAlive(t *testing.T) {
	srv, bodies := recordingOllama(t)
	p := fixedOllamaOf(srv.URL)
	p.Spec.Swappable = nil
	p.Spec.PinnedModel = ""
	r, _, _ := inlineReconciler(t, p)
	snap := engine.Snapshot{ModelStates: map[string]engine.ModelState{vllmModel14: engine.StateAvailable}}
	if pending := r.holdFixedModel(context.Background(), p, srv.Client(), snap); pending != "" || len(bodies()) != 0 {
		t.Errorf("pending %q bodies %v", pending, bodies())
	}
}

func TestAFixedOllamaServerIsReconciledOftenToAssertItsKeepAlive(t *testing.T) {
	p := fixedOllamaOf("http://x")
	if got := fixedRefreshAfter(p, 5*time.Minute); got != fixedModelRefresh {
		t.Errorf("got %v", got)
	}
	if got := fixedRefreshAfter(p, 30*time.Second); got != 30*time.Second {
		t.Errorf("a shorter requeue stays: %v", got)
	}
	p.Spec.Swappable = nil
	if got := fixedRefreshAfter(p, 5*time.Minute); got != 5*time.Minute {
		t.Errorf("a swappable server keeps its requeue: %v", got)
	}
}

func capturingReconciler(works *[]func()) *ModelServerReconciler {
	r := &ModelServerReconciler{Spawn: func(f func()) { *works = append(*works, f) }}
	r.residency.now = func() time.Time { return testClock }
	return r
}

func asleepSnapshot() engine.Snapshot {
	return engine.Snapshot{ModelStates: map[string]engine.ModelState{vllmModel14: engine.StateAsleep}}
}

func TestTheWorkOnAFixedModelTakesTheServersTurn(t *testing.T) {
	adapter := asleepAwake()
	r := &ModelServerReconciler{}
	release, err := lifecycleTurns.lock(context.Background(), "turn-server")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	r.Spawn = func(f func()) { go func() { f(); close(done) }() }
	r.spawnResidency(context.Background(), "turn-server", 0, adapter, aiv1alpha1.ModelServerSpec{}, vllmModel14)

	select {
	case <-done:
		t.Fatal("the work ran while a lifecycle request held the server's turn")
	case <-time.After(50 * time.Millisecond):
	}
	release()
	<-done
	adapter.mu.Lock()
	defer adapter.mu.Unlock()
	if len(adapter.readied) != 1 {
		t.Errorf("readied = %v", adapter.readied)
	}
}

func TestTurningSwappableOffAndOnMidWakeStartsNoSecondJobAndDropsTheStaleResult(t *testing.T) {
	var works []func()
	r := capturingReconciler(&works)
	p := fixedVLLMOf("http://127.0.0.1:1")
	ctx := context.Background()

	if msg := r.holdFixedModel(ctx, p, http.DefaultClient, asleepSnapshot()); msg == "" || len(works) != 1 {
		t.Fatalf("the first wake starts one job: msg %q jobs %d", msg, len(works))
	}
	on := true
	p.Spec.Swappable = &on
	r.holdFixedModel(ctx, p, http.DefaultClient, asleepSnapshot())
	off := false
	p.Spec.Swappable = &off
	if msg := r.holdFixedModel(ctx, p, http.DefaultClient, asleepSnapshot()); msg == "" || len(works) != 1 {
		t.Fatalf("turning it back on and off mid-wake must not start a second job: msg %q jobs %d", msg, len(works))
	}

	works[0]() // the wake fails against the dead endpoint, as a result of the older generation
	if running, failure := r.residency.state(p.Name); running || failure != "" {
		t.Errorf("a stale result is dropped: running %v failure %q", running, failure)
	}
	if r.holdFixedModel(ctx, p, http.DefaultClient, asleepSnapshot()); len(works) != 2 {
		t.Errorf("the next reconcile starts the job of the current generation: jobs %d", len(works))
	}
}

func TestAFailedWakeIsRetriedWithAGrowingBackoffAndTheStaleMessageClears(t *testing.T) {
	now := testClock
	l := &residencyLog{now: func() time.Time { return now }}
	wantWaits := []time.Duration{residencyBackoffStart, 2 * residencyBackoffStart, 4 * residencyBackoffStart}
	for i, wait := range wantWaits {
		gen, ok := l.begin("s")
		if !ok {
			t.Fatalf("attempt %d must start", i+1)
		}
		if _, failure := l.state("s"); failure != "" {
			t.Errorf("attempt %d: the stale failure is cleared when a retry starts: %q", i+1, failure)
		}
		l.finish("s", gen, errors.New("boom"))
		if _, ok := l.begin("s"); ok {
			t.Errorf("attempt %d: no retry inside the backoff", i+1)
		}
		now = now.Add(wait - time.Second)
		if _, ok := l.begin("s"); ok {
			t.Errorf("attempt %d: still inside %v", i+1, wait)
		}
		now = now.Add(time.Second)
	}
	for range 10 {
		gen, _ := l.begin("s")
		l.finish("s", gen, errors.New("boom"))
		now = now.Add(residencyBackoffMax)
	}
	gen, ok := l.begin("s")
	l.finish("s", gen, errors.New("boom"))
	if !ok || l.failures["s"].retryAt.Sub(now) > residencyBackoffMax {
		t.Errorf("the backoff stops at %v", residencyBackoffMax)
	}
}

func TestAServerWhoseFixedModelIsBeingMadeResidentIsLookedAtSoon(t *testing.T) {
	v := newSleepyVLLM(t)
	r, key, _ := inlineReconciler(t, fixedVLLMOf(v.URL))
	result, err := r.Reconcile(context.Background(), ctrl.Request{NamespacedName: key})
	if err != nil || result.RequeueAfter != residencyRequeue {
		t.Errorf("result %+v err %v, want a requeue after %v", result, err, residencyRequeue)
	}
}

func TestAFixedServerPublishesOnlyItsFixedModel(t *testing.T) {
	kv := newKV()
	r := &ModelServerReconciler{StateStore: kv}
	p := fixedVLLMOf("http://a:8000")
	p.Spec.Servers = append(p.Spec.Servers, server(vllmModel8, "http://b:8000"))
	p.Spec.PinnedModel = vllmModel14
	p.Status.Capacity = &aiv1alpha1.DiscoveredCapacity{}
	r.probes.Store(p.Name, engine.Snapshot{
		LoadedKnown: true, Loaded: []aiv1alpha1.LoadedModel{{Name: vllmModel14}, {Name: vllmModel8}},
		ModelStates: map[string]engine.ModelState{vllmModel14: engine.StateAwake, vllmModel8: engine.StateAwake},
	})
	if err := r.publishState(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	wantOnlyThePinnedModel(t, kv.published(t, p.Name))
	on := true
	p.Spec.Swappable = &on
	p.Spec.PinnedModel = ""
	_ = r.publishState(context.Background(), p)
	if again := kv.published(t, p.Name); len(again.ModelStates) != 2 || again.FixedModel != "" {
		t.Errorf("a swappable server publishes every model: %v", again.ModelStates)
	}
}

func TestAFixedOllamaServerPublishesOnlyItsFixedModel(t *testing.T) {
	state := ServerState{
		FixedModel:                  vllmModel14,
		LoadedModels:                []string{vllmModel14, vllmModel8},
		LoadedModelFootprintsMiB:    map[string]int64{vllmModel14: 1, vllmModel8: 2},
		AvailableModelFootprintsMiB: map[string]int64{vllmModel8: 2},
		ModelStates:                 map[string]string{vllmModel14: "awake", vllmModel8: "available"},
	}
	restrictToFixedModel(&state)
	if len(state.LoadedModels) != 1 || len(state.LoadedModelFootprintsMiB) != 1 ||
		state.AvailableModelFootprintsMiB != nil || len(state.ModelStates) != 1 {
		t.Errorf("state = %+v", state)
	}
}

// wantOnlyThePinnedModel fails unless the state lists the pinned model and no other.
func wantOnlyThePinnedModel(t *testing.T, got ServerState) {
	t.Helper()
	if got.FixedModel != vllmModel14 || len(got.ModelStates) != 1 || got.ModelStates[vllmModel14] == "" {
		t.Errorf("modelStates %v fixedModel %q", got.ModelStates, got.FixedModel)
	}
	if len(got.ModelEndpoints) != 1 || got.ModelEndpoints[vllmModel14] == "" {
		t.Errorf("modelEndpoints = %v", got.ModelEndpoints)
	}
	for _, m := range got.LoadedModels {
		if m == vllmModel8 {
			t.Errorf("loadedModels = %v lists a model the server does not offer", got.LoadedModels)
		}
	}
}

// twoAwakeServers is a fixed vLLM server pinned to the first of two models, both awake.
func twoAwakeServers(t *testing.T) (*aiv1alpha1.ModelServer, *sleepyVLLM, *sleepyVLLM, engine.Snapshot) {
	t.Helper()
	pinned, other := newVLLMAt(t, vllmModel14, false), newVLLMAt(t, vllmModel8, false)
	p := fixedVLLMOf(pinned.URL)
	p.Spec.Servers = append(p.Spec.Servers, server(vllmModel8, other.URL))
	p.Spec.PinnedModel = vllmModel14
	snap := engine.Snapshot{ModelStates: map[string]engine.ModelState{
		vllmModel14: engine.StateAwake, vllmModel8: engine.StateAwake}}
	return p, pinned, other, snap
}

func TestAnAwakeFixedModelWithAnotherAwakeModelPutsTheOtherToSleepOnce(t *testing.T) {
	p, pinned, other, snap := twoAwakeServers(t)
	r, _, _ := inlineReconciler(t, p)
	ctx := context.Background()

	if msg := r.holdFixedModel(ctx, p, http.DefaultClient, snap); msg != "" {
		t.Errorf("the pinned model is awake, so the server stays ready: %q", msg)
	}
	if got := other.posted(); len(got) != 1 || got[0] != sleepPath {
		t.Errorf("the other awake model is put to sleep once, posts = %v", got)
	}
	if len(pinned.posted()) != 0 {
		t.Errorf("the pinned model is left alone: %v", pinned.posted())
	}

	snap.ModelStates[vllmModel8] = engine.StateAsleep
	r.holdFixedModel(ctx, p, http.DefaultClient, snap)
	r.holdFixedModel(ctx, p, http.DefaultClient, snap)
	if got := other.posted(); len(got) != 1 {
		t.Errorf("nothing more once it is asleep, posts = %v", got)
	}
}

func TestAnotherAwakeModelKeepsItsFootprintInTheStateUntilItSleeps(t *testing.T) {
	state := ServerState{
		FixedModel:               vllmModel14,
		LoadedModels:             []string{vllmModel14, vllmModel8},
		LoadedModelFootprintsMiB: map[string]int64{vllmModel14: 12_000, vllmModel8: 6_000},
		ModelStates:              map[string]string{vllmModel14: awakeState, vllmModel8: awakeState},
	}
	restrictToFixedModel(&state)
	if state.LoadedModelFootprintsMiB[vllmModel8] != 6_000 || len(state.LoadedModels) != 1 || len(state.ModelStates) != 1 {
		t.Errorf("the awake model's memory stays visible, not its offer: %+v", state)
	}

	asleep := ServerState{
		FixedModel:               vllmModel14,
		LoadedModelFootprintsMiB: map[string]int64{vllmModel14: 12_000, vllmModel8: 6_000},
		ModelStates:              map[string]string{vllmModel14: awakeState, vllmModel8: "asleep"},
	}
	restrictToFixedModel(&asleep)
	if _, held := asleep.LoadedModelFootprintsMiB[vllmModel8]; held || asleep.LoadedModelFootprintsMiB[vllmModel14] != 12_000 {
		t.Errorf("a sleeping model's footprint is dropped: %v", asleep.LoadedModelFootprintsMiB)
	}
}

const awakeState = string(engine.StateAwake)
