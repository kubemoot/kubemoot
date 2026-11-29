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
	f := &sleepyVLLM{asleep: true}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		switch {
		case r.Method == http.MethodPost:
			f.post(w, r)
		case r.URL.Path == "/v1/models":
			_, _ = fmt.Fprintf(w, `{"data":[{"id":%q}]}`, vllmModel14)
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
func inlineReconciler(t *testing.T, p *aiv1alpha1.ModelServer) (*ModelServerReconciler, types.NamespacedName, client.Client) {
	t.Helper()
	scheme := agentReconcileScheme(t)
	cli := fake.NewClientBuilder().WithScheme(scheme).WithObjects(p).WithStatusSubresource(p).Build()
	r := &ModelServerReconciler{Client: cli, Scheme: scheme, ConfigCache: NewConfigCache(), Spawn: func(f func()) { f() }}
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

func fixedVLLMOf(model, endpoint string) *aiv1alpha1.ModelServer {
	p := vllmServer(server(model, endpoint))
	off := false
	p.Spec.Swappable = &off
	return p
}

func TestAFixedVLLMModelFoundAsleepIsWokenOnceAndThenLeftAwake(t *testing.T) {
	v := newSleepyVLLM(t)
	r, key, cli := inlineReconciler(t, fixedVLLMOf(vllmModel14, v.URL))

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
	r, key, cli := inlineReconciler(t, fixedVLLMOf(vllmModel14, v.URL))

	reconcileOnce(t, r, key, cli)
	failed := reconcileOnce(t, r, key, cli)
	if failed.Status.Ready || !strings.Contains(failed.Status.Message, "failed") {
		t.Errorf("ready %v message %q", failed.Status.Ready, failed.Status.Message)
	}
	v.mu.Lock()
	v.wakeFail = false
	v.mu.Unlock()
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
