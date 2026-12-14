/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package enginetest

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	aiv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/internal/engine"
)

const (
	// ConformanceModel is the model name every conformance check asks for.
	ConformanceModel = "qwen3:14b"

	// DefaultPatience bounds a wait that should end on a state long before it; it
	// is a safety net, never the flow control of a check.
	DefaultPatience = 30 * time.Second

	missingModel = "no-such-model"
)

// The names of the conformance checks, in the order they run.
const (
	CheckListsModel       = "probe lists the served model"
	CheckServerDown       = "probe of a server that is down fails"
	CheckServerError      = "probe of a server that answers with an error fails"
	CheckModelMissing     = "probe never reports a missing model as ready"
	CheckMalformedMetrics = "probe leaves malformed engine metrics unknown"
	CheckEngineState      = "probe reports engine state it can read and leaves the rest unknown"
	CheckSlowResponse     = "probe of a slow server ends when the caller gives up"
	CheckReadOnlyProbe    = "probe sends no request that changes the server"
	CheckLifecycle        = "ready and release follow the engine's capacity rule"
)

// Case is one adapter under test, with the fake server that stands in for its engine.
type Case struct {
	// Name labels the sub-tests.
	Name string
	// Profile is the engine the fake server behaves like.
	Profile Profile
	// Factory builds the adapter under test.
	Factory engine.Factory
	// Spec is the ModelServer spec that points the adapter at the fake server.
	Spec func(endpoint string, models []string) aiv1alpha1.ModelServerSpec
	// ProbePath is a path the adapter reads on every probe; the slow-answer check
	// holds it.
	ProbePath string
	// RequestCounts is true when the engine publishes running and waiting
	// requests and cache use, so the adapter must report them. False means the
	// engine publishes none and the adapter must report them unknown, never zero.
	RequestCounts bool
	// Lifecycle is true when the engine loads and unloads models on request, so
	// Ready and Release act on the server. False is fixed capacity: both do
	// nothing and send no request.
	Lifecycle bool
	// Patience is how long a wait may last before the check gives up; zero means
	// DefaultPatience.
	Patience time.Duration
}

func (c Case) patience() time.Duration {
	if c.Patience > 0 {
		return c.Patience
	}
	return DefaultPatience
}

// rig is one check's fake server and adapter.
type rig struct {
	fake     *Fake
	adapter  engine.Adapter
	spec     aiv1alpha1.ModelServerSpec
	patience time.Duration
}

func (c Case) rig(t testing.TB, mutate func(*Config)) rig {
	t.Helper()
	cfg := Config{Profile: c.Profile, Models: []string{ConformanceModel}, ContextLength: 8192}
	if mutate != nil {
		mutate(&cfg)
	}
	fake := New(t, cfg)
	return rig{fake: fake, adapter: c.Factory(fake.Client()), spec: c.Spec(fake.URL, []string{ConformanceModel}), patience: c.patience()}
}

type check struct {
	name string
	run  func(t testing.TB, c Case)
}

// checks is the conformance table: every adapter passes every row.
var checks = []check{
	{CheckListsModel, checkProbeListsModel},
	{CheckServerDown, checkProbeDown},
	{CheckServerError, checkProbeServerError},
	{CheckModelMissing, checkProbeModelMissing},
	{CheckMalformedMetrics, checkProbeMalformedMetrics},
	{CheckEngineState, checkProbeEngineState},
	{CheckSlowResponse, checkProbeSlow},
	{CheckReadOnlyProbe, checkProbeReadOnly},
	{CheckLifecycle, checkLifecycle},
}

// Run runs every conformance check against every case. An adapter that passes
// is one the operator can publish server state from without engine-specific code.
func Run(t *testing.T, cases []Case) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			for _, ch := range checks {
				t.Run(ch.name, func(t *testing.T) { ch.run(t, c) })
			}
		})
	}
}

// probe calls the adapter with a context that ends the check when it hangs.
func probe(t testing.TB, r rig) (engine.Snapshot, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), r.patience)
	defer cancel()
	return r.adapter.Probe(ctx, r.spec)
}

// mustProbe is a probe that has to succeed.
func mustProbe(t testing.TB, r rig) engine.Snapshot {
	t.Helper()
	snap, err := probe(t, r)
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	return snap
}

// mustSucceed fails the check when the named adapter call returned an error.
func mustSucceed(t testing.TB, call string, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s: %v", call, err)
	}
}

func checkProbeListsModel(t testing.TB, c Case) {
	snap := mustProbe(t, c.rig(t, nil))
	if !knows(snap, ConformanceModel) {
		t.Errorf("snapshot does not name %q: %+v", ConformanceModel, snap)
	}
}

// knows is true when the snapshot names the model in any of its lists.
func knows(snap engine.Snapshot, model string) bool {
	if _, ok := snap.ModelStates[model]; ok {
		return true
	}
	for _, m := range snap.Available {
		if m.Name == model {
			return true
		}
	}
	for _, m := range snap.Loaded {
		if m.Name == model {
			return true
		}
	}
	return false
}

func checkProbeDown(t testing.TB, c Case) {
	r := c.rig(t, nil)
	r.fake.Close()
	if _, err := probe(t, r); err == nil {
		t.Error("Probe of a closed server returned no error")
	}
}

func checkProbeServerError(t testing.TB, c Case) {
	r := c.rig(t, func(cfg *Config) { cfg.FailAll = http.StatusInternalServerError })
	if _, err := probe(t, r); err == nil {
		t.Error("Probe of a server that answers 500 to everything returned no error")
	}
}

func checkProbeModelMissing(t testing.TB, c Case) {
	r := c.rig(t, func(cfg *Config) { cfg.Models = []string{"some-other-model"} })
	snap, err := probe(t, r)
	if err != nil {
		return // refusing a server that does not serve the model is allowed
	}
	if state := snap.ModelStates[ConformanceModel]; state != "" {
		t.Errorf("a model the server does not have is reported %q", state)
	}
	if knows(snap, ConformanceModel) {
		t.Errorf("snapshot names %q, which the server does not serve", ConformanceModel)
	}
}

func checkProbeMalformedMetrics(t testing.TB, c Case) {
	r := c.rig(t, func(cfg *Config) { cfg.MalformedMetrics = true; cfg.Running = 7 })
	snap, err := probe(t, r)
	if err != nil {
		return // refusing an unreadable engine is allowed; inventing numbers is not
	}
	if snap.RequestsRunning != nil || snap.RequestsWaiting != nil || snap.KVCacheUsage != nil {
		t.Errorf("malformed metrics produced figures: running %v, waiting %v, cache %v",
			snap.RequestsRunning, snap.RequestsWaiting, snap.KVCacheUsage)
	}
}

func checkProbeEngineState(t testing.TB, c Case) {
	r := c.rig(t, func(cfg *Config) { cfg.Running, cfg.Waiting, cfg.KVCache = 3, 2, 0.25 })
	snap := mustProbe(t, r)
	if c.RequestCounts {
		expectCounts(t, snap)
		return
	}
	if snap.RequestsRunning != nil || snap.RequestsWaiting != nil || snap.KVCacheUsage != nil || snap.MetricsRead {
		t.Errorf("an engine with no metrics must leave the counts unknown, not zero: %+v", snap)
	}
}

// expectCounts checks the figures the fake publishes: 3 running, 2 waiting, cache 0.25.
func expectCounts(t testing.TB, snap engine.Snapshot) {
	t.Helper()
	if snap.RequestsRunning == nil || *snap.RequestsRunning != 3 || snap.RequestsWaiting == nil || *snap.RequestsWaiting != 2 {
		t.Errorf("request counts = %v running, %v waiting; want 3 and 2", snap.RequestsRunning, snap.RequestsWaiting)
	}
	if snap.KVCacheUsage == nil || *snap.KVCacheUsage != 0.25 {
		t.Errorf("cache use = %v, want 0.25", snap.KVCacheUsage)
	}
	if !snap.MetricsRead {
		t.Error("the counts were read from the engine's metrics, so MetricsRead must be true")
	}
}

// checkProbeSlow holds the probe's answer, waits until the server has the
// request, then cancels the caller: the probe must return an error, not hang.
func checkProbeSlow(t testing.TB, c Case) {
	r := c.rig(t, nil)
	release := r.fake.Hold(c.ProbePath)
	defer release()
	ctx, cancel := context.WithTimeout(context.Background(), r.patience)
	defer cancel()
	probeCtx, giveUp := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() {
		_, err := r.adapter.Probe(probeCtx, r.spec)
		done <- err
	}()
	if err := r.fake.WaitFor(ctx, func(reqs []string) bool { return contains(reqs, "GET "+c.ProbePath) }); err != nil {
		t.Fatalf("the server never received the probe: %v", err)
	}
	giveUp()
	select {
	case err := <-done:
		if err == nil {
			t.Error("a probe the caller cancelled returned no error")
		}
	case <-ctx.Done():
		t.Fatal("the probe did not return after the caller gave up")
	}
}

func contains(reqs []string, want string) bool {
	for _, r := range reqs {
		if r == want {
			return true
		}
	}
	return false
}

// checkProbeReadOnly: a probe only reads. It never loads, wakes or sleeps a model.
func checkProbeReadOnly(t testing.TB, c Case) {
	r := c.rig(t, nil)
	mustProbe(t, r)
	for _, req := range r.fake.Requests() {
		if !strings.HasPrefix(req, http.MethodGet+" ") {
			t.Errorf("Probe sent %q; a probe must not change the server", req)
		}
	}
}

func checkLifecycle(t testing.TB, c Case) {
	if c.Lifecycle {
		checkLifecycleActs(t, c)
		return
	}
	r := c.rig(t, nil)
	ctx := context.Background()
	for _, model := range []string{ConformanceModel, missingModel} {
		mustSucceed(t, "Ready", r.adapter.Ready(ctx, r.spec, model))
		mustSucceed(t, "Release", r.adapter.Release(ctx, r.spec, model))
	}
	if reqs := r.fake.Requests(); len(reqs) != 0 {
		t.Errorf("a fixed-capacity adapter sent %v; it cannot load or unload, so it sends nothing", reqs)
	}
}

// checkLifecycleActs readies and releases a model that starts out not awake and
// reads the result back through Probe, the way the operator does.
func checkLifecycleActs(t testing.TB, c Case) {
	r := c.rig(t, func(cfg *Config) { cfg.Sleeping = true })
	ctx := context.Background()
	mustSucceed(t, "Ready", r.adapter.Ready(ctx, r.spec, ConformanceModel))
	expectState(t, r, engine.StateAwake)
	mustSucceed(t, "Release", r.adapter.Release(ctx, r.spec, ConformanceModel))
	if got := stateOf(t, r); got == engine.StateAwake {
		t.Error("model is still awake after Release")
	}
	if err := r.adapter.Ready(ctx, r.spec, missingModel); err == nil {
		t.Error("Ready of a model the server does not have returned no error")
	}
}

func stateOf(t testing.TB, r rig) engine.ModelState {
	t.Helper()
	return mustProbe(t, r).ModelStates[ConformanceModel]
}

func expectState(t testing.TB, r rig, want engine.ModelState) {
	t.Helper()
	if got := stateOf(t, r); got != want {
		t.Errorf("model state = %q, want %q", got, want)
	}
}
