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
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	aiv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/internal/engine"
	"github.com/kubemoot/kubemoot/operator/pkg/bus"
)

// fakeAdapter is an engine adapter whose models have a state the test controls.
type fakeAdapter struct {
	mu        sync.Mutex
	states    map[string]engine.ModelState
	readied   []string
	released  []string
	readyErr  error
	probeErr  error
	lagProbes int // probes after an action that still report the old state
	pending   map[string]engine.ModelState
	inAction  atomic.Int32
	overlap   atomic.Bool
	hold      time.Duration
	// drains, when set, is a model the adapter reports draining while it makes another ready.
	drains string
	// placedSeen is what the adapter was told about the calls placed on the draining model.
	placedSeen int
}

func (f *fakeAdapter) Probe(_ context.Context, _ aiv1alpha1.ModelServerSpec) (engine.Snapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.probeErr != nil {
		return engine.Snapshot{}, f.probeErr
	}
	if len(f.pending) > 0 {
		if f.lagProbes > 0 {
			f.lagProbes--
		} else {
			for m, s := range f.pending {
				f.states[m] = s
			}
			f.pending = nil
		}
	}
	out := map[string]engine.ModelState{}
	for m, s := range f.states {
		out[m] = s
	}
	return engine.Snapshot{ModelStates: out}, nil
}

func (f *fakeAdapter) change(model string, to engine.ModelState) error {
	if f.inAction.Add(1) > 1 {
		f.overlap.Store(true)
	}
	defer f.inAction.Add(-1)
	time.Sleep(f.hold)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.lagProbes > 0 {
		f.pending = map[string]engine.ModelState{model: to}
		return nil
	}
	f.states[model] = to
	return nil
}

func (f *fakeAdapter) Ready(ctx context.Context, _ aiv1alpha1.ModelServerSpec, model string) error {
	f.mu.Lock()
	f.readied = append(f.readied, model)
	err := f.readyErr
	f.mu.Unlock()
	if f.drains != "" {
		_ = engine.NotifyDraining(ctx, []string{f.drains}, true)
		time.Sleep(f.hold) // the drain polls after a while
		f.placedSeen, _ = engine.PlacedCalls(ctx, []string{f.drains})
		defer func() { _ = engine.NotifyDraining(ctx, []string{f.drains}, false) }()
	}
	if err != nil {
		return err
	}
	return f.change(model, engine.StateAwake)
}

func (f *fakeAdapter) Release(_ context.Context, _ aiv1alpha1.ModelServerSpec, model string) error {
	f.mu.Lock()
	f.released = append(f.released, model)
	f.mu.Unlock()
	return f.change(model, engine.StateAsleep)
}

type recordingRefresher struct {
	mu    sync.Mutex
	calls []int64
	// drains is each SetDraining call, as "model:true" or "model:false".
	drains []string
	// placed is the ticket ids PlacedCalls answers.
	placed []string
}

func (r *recordingRefresher) PlacedCalls(_ context.Context, _ *aiv1alpha1.ModelServer, _ []string) ([]string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.placed, nil
}

func (r *recordingRefresher) SetDraining(_ context.Context, _ *aiv1alpha1.ModelServer, models []string, draining bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, m := range models {
		r.drains = append(r.drains, fmt.Sprintf("%s:%t", m, draining))
	}
	return nil
}

func (r *recordingRefresher) RefreshAfterSwitch(_ context.Context, _ *aiv1alpha1.ModelServer, _ string, ms int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, ms)
}

const lifecycleServerName = "vllm-rig0"

func lifecycleServer(t *testing.T, adapter *fakeAdapter, servers ...*aiv1alpha1.ModelServer) (*ModelLifecycleServer, *recordingRefresher) {
	t.Helper()
	scheme := agentReconcileScheme(t)
	builder := fake.NewClientBuilder().WithScheme(scheme)
	for _, p := range servers {
		builder = builder.WithObjects(p)
	}
	registry := engine.NewRegistry()
	factory := func(*http.Client) engine.Adapter { return adapter }
	registry.Register(aiv1alpha1.ServerTypeVLLM, factory)
	registry.Register(aiv1alpha1.ServerTypeOllama, factory)
	ref := &recordingRefresher{}
	return &ModelLifecycleServer{
		Reader: builder.Build(), Refresher: ref, Engines: registry,
		PollInterval: time.Millisecond, SafetyLimit: 300 * time.Millisecond,
	}, ref
}

func namedServer(name string, typ aiv1alpha1.ServerType) *aiv1alpha1.ModelServer {
	return &aiv1alpha1.ModelServer{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: testNS1},
		Spec:       aiv1alpha1.ModelServerSpec{Type: typ},
	}
}

func request(t *testing.T, action bus.ModelLifecycleRequestAction, model string) []byte {
	t.Helper()
	raw, err := json.Marshal(bus.ModelLifecycleRequest{Action: action, Model: model})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

var lifecycleSubject = bus.ModelLifecycleSubject(lifecycleServerName)

func asleepAwake() *fakeAdapter {
	return &fakeAdapter{states: map[string]engine.ModelState{vllmModel14: engine.StateAsleep, candModel32: engine.StateAwake}}
}

func TestReadyWakesAnAsleepModelAndRepliesOnceItIsAwake(t *testing.T) {
	adapter := asleepAwake()
	adapter.lagProbes = 3 // the server reports asleep for a few probes after the wake was answered
	s, ref := lifecycleServer(t, adapter, namedServer(lifecycleServerName, aiv1alpha1.ServerTypeVLLM))
	reply := s.Handle(context.Background(), lifecycleSubject, request(t, bus.ModelLifecycleRequestActionReady, vllmModel14))
	if !reply.Ok || reply.State != bus.ModelLifecycleReplyStateAwake {
		t.Fatalf("reply = %+v", reply)
	}
	if len(adapter.readied) != 1 || adapter.states[vllmModel14] != engine.StateAwake {
		t.Errorf("readied %v, state %v", adapter.readied, adapter.states)
	}
	if len(ref.calls) != 1 {
		t.Errorf("the state must be published once: %v", ref.calls)
	}
}

func TestReadyOnAnAwakeModelDoesNothing(t *testing.T) {
	adapter := asleepAwake()
	s, ref := lifecycleServer(t, adapter, namedServer(lifecycleServerName, aiv1alpha1.ServerTypeVLLM))
	reply := s.Handle(context.Background(), lifecycleSubject, request(t, bus.ModelLifecycleRequestActionReady, candModel32))
	if !reply.Ok || reply.SwitchMs != 0 || len(adapter.readied) != 0 || len(ref.calls) != 0 {
		t.Errorf("reply %+v readied %v published %v", reply, adapter.readied, ref.calls)
	}
}

func TestReleasePutsAnAwakeModelToSleep(t *testing.T) {
	adapter := asleepAwake()
	s, _ := lifecycleServer(t, adapter, namedServer(lifecycleServerName, aiv1alpha1.ServerTypeVLLM))
	reply := s.Handle(context.Background(), lifecycleSubject, request(t, bus.ModelLifecycleRequestActionRelease, candModel32))
	if !reply.Ok || reply.State != bus.ModelLifecycleReplyStateAsleep || reply.SwitchMs != 0 {
		t.Fatalf("reply = %+v", reply)
	}
	if len(adapter.released) != 1 {
		t.Errorf("released = %v", adapter.released)
	}
	again := s.Handle(context.Background(), lifecycleSubject, request(t, bus.ModelLifecycleRequestActionRelease, candModel32))
	if !again.Ok || len(adapter.released) != 1 {
		t.Errorf("an asleep model needs nothing: %+v released %v", again, adapter.released)
	}
}

func TestRequestsThatCannotBeServedAreRefusedWithAReason(t *testing.T) {
	adapter := asleepAwake()
	s, _ := lifecycleServer(t, adapter,
		namedServer(lifecycleServerName, aiv1alpha1.ServerTypeVLLM),
		namedServer("ollama-cpu", aiv1alpha1.ServerTypeOllama))
	good := request(t, bus.ModelLifecycleRequestActionReady, vllmModel14)
	cases := map[string]struct {
		subject string
		body    []byte
	}{
		"malformed body": {lifecycleSubject, []byte("{")},
		"no model":       {lifecycleSubject, request(t, bus.ModelLifecycleRequestActionReady, "")},
		"unknown action": {lifecycleSubject, []byte(`{"action":"reboot","model":"m"}`)},
		"unknown server": {bus.ModelLifecycleSubject("nope"), good},
		"ollama server":  {bus.ModelLifecycleSubject("ollama-cpu"), good},
		"unknown model":  {lifecycleSubject, request(t, bus.ModelLifecycleRequestActionReady, "other")},
	}
	for name, c := range cases {
		reply := s.Handle(context.Background(), c.subject, c.body)
		if reply.Ok || reply.Error == "" {
			t.Errorf("%s: reply = %+v, want a refusal with a reason", name, reply)
		}
	}
	if len(adapter.readied) != 0 {
		t.Errorf("nothing may be woken for a refused request: %v", adapter.readied)
	}
}

func TestAnAdapterFailureIsTheReply(t *testing.T) {
	adapter := asleepAwake()
	adapter.readyErr = errors.New("putting \"qwen3:32b\" to sleep: POST /sleep returned 500")
	s, ref := lifecycleServer(t, adapter, namedServer(lifecycleServerName, aiv1alpha1.ServerTypeVLLM))
	reply := s.Handle(context.Background(), lifecycleSubject, request(t, bus.ModelLifecycleRequestActionReady, vllmModel14))
	if reply.Ok || reply.Error != adapter.readyErr.Error() || len(ref.calls) != 0 {
		t.Errorf("reply %+v published %v", reply, ref.calls)
	}
	adapter.probeErr = errors.New("no server answered")
	if r := s.Handle(context.Background(), lifecycleSubject, request(t, bus.ModelLifecycleRequestActionReady, vllmModel14)); r.Ok {
		t.Errorf("a server that cannot be probed cannot be asked: %+v", r)
	}
}

func TestAServerThatNeverReportsTheStateEndsAtTheSafetyLimit(t *testing.T) {
	adapter := asleepAwake()
	adapter.lagProbes = 1 << 30 // the state never follows the action
	s, ref := lifecycleServer(t, adapter, namedServer(lifecycleServerName, aiv1alpha1.ServerTypeVLLM))
	start := time.Now()
	reply := s.Handle(context.Background(), lifecycleSubject, request(t, bus.ModelLifecycleRequestActionReady, vllmModel14))
	if reply.Ok || len(ref.calls) != 0 {
		t.Fatalf("reply %+v published %v", reply, ref.calls)
	}
	if time.Since(start) < 250*time.Millisecond {
		t.Errorf("gave up after %v, before the safety limit", time.Since(start))
	}
}

func TestRequestsOnOneServerNeverInterleave(t *testing.T) {
	adapter := asleepAwake()
	adapter.hold = 30 * time.Millisecond
	s, _ := lifecycleServer(t, adapter, namedServer(lifecycleServerName, aiv1alpha1.ServerTypeVLLM))
	var wg sync.WaitGroup
	for _, m := range []string{vllmModel14, candModel32, vllmModel14} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.Handle(context.Background(), lifecycleSubject, request(t, bus.ModelLifecycleRequestActionReady, m))
		}()
	}
	wg.Wait()
	if adapter.overlap.Load() {
		t.Error("two wakes ran on one accelerator at once")
	}
}

func TestTheServerIsFoundByItsEscapedNameNotItsNamespace(t *testing.T) {
	adapter := asleepAwake()
	s, _ := lifecycleServer(t, adapter, namedServer("vllm.rig0", aiv1alpha1.ServerTypeVLLM))
	reply := s.Handle(context.Background(), bus.ModelLifecycleSubject("vllm.rig0"), request(t, bus.ModelLifecycleRequestActionReady, vllmModel14))
	if !reply.Ok {
		t.Errorf("a name with a dot is one subject token: %+v", reply)
	}
}

func TestSwitchTimesAreKeptPerServerAndMergedIntoThePublishedState(t *testing.T) {
	var l switchLog
	l.Record("a", "m1", 900)
	l.Record("a", "m2", 0) // an already-awake model is not a switch
	l.Record("b", "m1", 4100)
	if got := l.For("a"); len(got) != 1 || got["m1"] != 900 {
		t.Errorf("For(a) = %v", got)
	}
	merged := mergeSwitchCosts(map[string]int64{"m1": 5, "x": 7}, l.For("a"))
	if merged["m1"] != 900 || merged["x"] != 7 {
		t.Errorf("merged = %v: observed wins, reported others stay", merged)
	}
	if got := mergeSwitchCosts(map[string]int64{"x": 1}, nil); got["x"] != 1 || len(got) != 1 {
		t.Errorf("nothing observed leaves what the engine reported: %v", got)
	}
	l.Forget("a")
	if l.For("a") != nil || l.For("b")["m1"] != 4100 {
		t.Error("Forget must drop one server only")
	}
}

func TestRefreshAfterSwitchRecordsTheCostForThePublishedState(t *testing.T) {
	r := &ModelServerReconciler{}
	p := vllmServer()
	srv := fakeVLLM{metrics: vllmMetrics(0, 0, 0)}.start(t, vllmModel14)
	p.Spec.Servers = []aiv1alpha1.VLLMServer{server(vllmModel14, srv.URL)}
	r.RefreshAfterSwitch(context.Background(), p, vllmModel14, 1234)
	if got := r.switches.For(p.Name)[vllmModel14]; got != 1234 {
		t.Errorf("recorded %d, want 1234", got)
	}
}

func TestARequestQueuedBehindAStuckWakeEndsAtTheSafetyLimit(t *testing.T) {
	adapter := asleepAwake()
	adapter.hold = 2 * time.Second // the first wake outlasts the 300 ms safety limit
	s, _ := lifecycleServer(t, adapter, namedServer(lifecycleServerName, aiv1alpha1.ServerTypeVLLM))
	first := make(chan bus.ModelLifecycleReply, 1)
	go func() {
		first <- s.Handle(context.Background(), lifecycleSubject, request(t, bus.ModelLifecycleRequestActionReady, vllmModel14))
	}()
	time.Sleep(50 * time.Millisecond) // the first request holds the server's turn
	start := time.Now()
	queued := s.Handle(context.Background(), lifecycleSubject, request(t, bus.ModelLifecycleRequestActionRelease, candModel32))
	if queued.Ok || time.Since(start) > time.Second {
		t.Errorf("the queued request must give up with the limit, not wait for the stuck one: %+v after %v", queued, time.Since(start))
	}
	<-first
}

func TestTwoRequestsToWakeTheSameModelWakeItOnce(t *testing.T) {
	adapter := asleepAwake()
	adapter.hold = 50 * time.Millisecond
	s, ref := lifecycleServer(t, adapter, namedServer(lifecycleServerName, aiv1alpha1.ServerTypeVLLM))
	replies := make(chan bus.ModelLifecycleReply, 2)
	for range 2 {
		go func() {
			replies <- s.Handle(context.Background(), lifecycleSubject, request(t, bus.ModelLifecycleRequestActionReady, vllmModel14))
		}()
	}
	for range 2 {
		if r := <-replies; !r.Ok || r.State != bus.ModelLifecycleReplyStateAwake {
			t.Fatalf("reply = %+v", r)
		}
	}
	if len(adapter.readied) != 1 || len(ref.calls) != 1 {
		t.Errorf("the second request waited on the first wake instead of waking again: readied %v, published %v",
			adapter.readied, ref.calls)
	}
}

func TestTheSwitchPublishesTheDrainingStateAroundTheWait(t *testing.T) {
	adapter := asleepAwake()
	adapter.drains = candModel32
	s, ref := lifecycleServer(t, adapter, namedServer(lifecycleServerName, aiv1alpha1.ServerTypeVLLM))
	reply := s.Handle(context.Background(), lifecycleSubject, request(t, bus.ModelLifecycleRequestActionReady, vllmModel14))
	if !reply.Ok {
		t.Fatalf("reply = %+v", reply)
	}
	if got := fmt.Sprint(ref.drains); got != "[qwen3:32b:true qwen3:32b:false]" {
		t.Errorf("draining must be published, then cleared: %s", got)
	}
}

func requestFor(t *testing.T, model, ticket string) []byte {
	t.Helper()
	raw, err := json.Marshal(bus.ModelLifecycleRequest{Action: bus.ModelLifecycleRequestActionReady, Model: model, TicketID: ticket})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// drainWhileAWaiterQueues runs a switch that reports draining of candModel32 and, while it holds
// the turn, queues a ready request for candModel32 with the given ticket id (none when empty).
// It returns how many placed calls the adapter was told were outstanding.
func drainWhileAWaiterQueues(t *testing.T, tickets []string, waiterTicket string) int {
	t.Helper()
	adapter := asleepAwake()
	adapter.drains = candModel32
	adapter.hold = 40 * time.Millisecond
	s, ref := lifecycleServer(t, adapter, namedServer(lifecycleServerName, aiv1alpha1.ServerTypeVLLM))
	ref.placed = tickets

	first := make(chan bus.ModelLifecycleReply, 1)
	go func() {
		first <- s.Handle(context.Background(), lifecycleSubject, request(t, bus.ModelLifecycleRequestActionReady, vllmModel14))
	}()
	time.Sleep(10 * time.Millisecond) // the first request holds the turn
	second := make(chan bus.ModelLifecycleReply, 1)
	go func() {
		second <- s.Handle(context.Background(), lifecycleSubject, requestFor(t, candModel32, waiterTicket))
	}()
	<-first
	<-second
	s.waitMu.Lock()
	left := len(s.waiting)
	s.waitMu.Unlock()
	if left != 0 {
		t.Errorf("the waiting map holds %d entries after both requests ended, want it empty", left)
	}
	return adapter.placedSeen
}

func TestACallWaitingForTheSwitchWithItsTicketIsNotCountedAsPlacedWork(t *testing.T) {
	// two tickets on the draining model: t-run is a running call, t-wait is the call waiting for this switch
	if got := drainWhileAWaiterQueues(t, []string{"t-run", "t-wait"}, "t-wait"); got != 1 {
		t.Errorf("outstanding = %d, want only the running call's ticket", got)
	}
}

func TestAReadyRequestWithNoTicketDoesNotHideAnInFlightTicket(t *testing.T) {
	// a ready request that carries no ticket (a warm-up outside a placed call) waits too, but
	// it stands for no ticket, so both tickets are still outstanding
	if got := drainWhileAWaiterQueues(t, []string{"t-run", "t-other"}, ""); got != 2 {
		t.Errorf("outstanding = %d, want both tickets", got)
	}
}

func fixedLifecycleServer() *aiv1alpha1.ModelServer {
	off := false
	srv := namedServer(lifecycleServerName, aiv1alpha1.ServerTypeVLLM)
	srv.Spec.Swappable = &off
	srv.Spec.PinnedModel = vllmModel14
	srv.Spec.Servers = []aiv1alpha1.VLLMServer{
		{Model: vllmModel14, Endpoint: "http://a:8000"}, {Model: candModel32, Endpoint: "http://b:8000"}}
	return srv
}

func TestAFixedModelThatIsAsleepIsWokenAndNothingIsSlept(t *testing.T) {
	adapter := asleepAwake()
	s, _ := lifecycleServer(t, adapter, fixedLifecycleServer())
	reply := s.Handle(context.Background(), lifecycleSubject, request(t, bus.ModelLifecycleRequestActionReady, vllmModel14))
	if !reply.Ok || reply.State != bus.ModelLifecycleReplyStateAwake || len(adapter.readied) != 1 {
		t.Errorf("reply %+v readied %v", reply, adapter.readied)
	}
	if len(adapter.released) != 0 {
		t.Errorf("nothing is slept: %v", adapter.released)
	}
}

func TestAFixedModelAlreadyAwakeNeedsNothingAndTheReplyIsItsRealState(t *testing.T) {
	adapter := &fakeAdapter{states: map[string]engine.ModelState{vllmModel14: engine.StateAwake}}
	s, _ := lifecycleServer(t, adapter, fixedLifecycleServer())
	reply := s.Handle(context.Background(), lifecycleSubject, request(t, bus.ModelLifecycleRequestActionReady, vllmModel14))
	if !reply.Ok || reply.State != bus.ModelLifecycleReplyStateAwake || len(adapter.readied) != 0 {
		t.Errorf("reply %+v readied %v", reply, adapter.readied)
	}
}

func TestAReleaseOfAFixedModelIsRefusedWithTheStateTheServerReports(t *testing.T) {
	for state, want := range map[engine.ModelState]bus.ModelLifecycleReplyState{
		engine.StateAwake: bus.ModelLifecycleReplyStateAwake, engine.StateAsleep: bus.ModelLifecycleReplyStateAsleep,
	} {
		adapter := &fakeAdapter{states: map[string]engine.ModelState{vllmModel14: state}}
		s, _ := lifecycleServer(t, adapter, fixedLifecycleServer())
		reply := s.Handle(context.Background(), lifecycleSubject, request(t, bus.ModelLifecycleRequestActionRelease, vllmModel14))
		if reply.Ok || reply.State != want || len(adapter.released) != 0 {
			t.Errorf("state %s: reply %+v released %v", state, reply, adapter.released)
		}
	}
}

func TestAFixedServerRefusesAModelItDoesNotOffer(t *testing.T) {
	adapter := asleepAwake()
	s, _ := lifecycleServer(t, adapter, fixedLifecycleServer())
	reply := s.Handle(context.Background(), lifecycleSubject, request(t, bus.ModelLifecycleRequestActionReady, candModel32))
	if reply.Ok || len(adapter.readied) != 0 || len(adapter.released) != 0 {
		t.Errorf("reply %+v readied %v released %v", reply, adapter.readied, adapter.released)
	}
}

func TestTurningSwappableOffAndOnChangesWhatTheServerDoes(t *testing.T) {
	srv := fixedLifecycleServer()
	adapter := asleepAwake()
	s, _ := lifecycleServer(t, adapter, srv)
	refused := s.Handle(context.Background(), lifecycleSubject, request(t, bus.ModelLifecycleRequestActionRelease, candModel32))
	if refused.Ok || len(adapter.released) != 0 {
		t.Fatalf("fixed: reply %+v released %v", refused, adapter.released)
	}

	on := true
	srv.Spec.Swappable = &on
	srv.Spec.PinnedModel = ""
	swappable, _ := lifecycleServer(t, adapter, srv)
	reply := swappable.Handle(context.Background(), lifecycleSubject, request(t, bus.ModelLifecycleRequestActionRelease, candModel32))
	if !reply.Ok || len(adapter.released) != 1 {
		t.Errorf("swappable again: reply %+v released %v", reply, adapter.released)
	}
}
