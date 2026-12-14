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
	"testing"
	"time"

	aiv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/internal/engine"
)

const (
	// ConformanceModel is the model name every conformance check asks for.
	ConformanceModel = "qwen3:14b"

	// safetyNet bounds a wait that should end on a state long before it; it is
	// never the flow control of a check.
	safetyNet = 30 * time.Second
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
}

// rig is one check's fake server and adapter.
type rig struct {
	fake    *Fake
	adapter engine.Adapter
	spec    aiv1alpha1.ModelServerSpec
}

func (c Case) rig(t *testing.T, mutate func(*Config)) rig {
	t.Helper()
	cfg := Config{Profile: c.Profile, Models: []string{ConformanceModel}, ContextLength: 8192}
	if mutate != nil {
		mutate(&cfg)
	}
	fake := New(t, cfg)
	return rig{fake: fake, adapter: c.Factory(fake.Client()), spec: c.Spec(fake.URL, []string{ConformanceModel})}
}

// checks is the conformance table: every adapter passes every row.
var checks = []struct {
	name string
	run  func(t *testing.T, c Case)
}{
	{"probe lists the served model", checkProbeListsModel},
	{"probe of a server that is down fails", checkProbeDown},
	{"probe of a server that answers with an error fails", checkProbeServerError},
	{"probe never reports a missing model as ready", checkProbeModelMissing},
	{"probe leaves malformed engine metrics unknown", checkProbeMalformedMetrics},
	{"probe reports engine state it can read and leaves the rest unknown", checkProbeEngineState},
	{"probe of a slow server ends when the caller gives up", checkProbeSlow},
	{"ready and release follow the engine's capacity rule", checkLifecycle},
}

// Run runs every conformance check against every case. An adapter that passes
// is one the operator can publish server state from without engine-specific code.
func Run(t *testing.T, cases []Case) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			for _, check := range checks {
				t.Run(check.name, func(t *testing.T) { check.run(t, c) })
			}
		})
	}
}

// probe calls the adapter with a context that ends the check when it hangs.
func probe(t *testing.T, r rig) (engine.Snapshot, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), safetyNet)
	defer cancel()
	return r.adapter.Probe(ctx, r.spec)
}

func checkProbeListsModel(t *testing.T, c Case) {
	snap, err := probe(t, c.rig(t, nil))
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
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

func checkProbeDown(t *testing.T, c Case) {
	r := c.rig(t, nil)
	r.fake.Close()
	if _, err := probe(t, r); err == nil {
		t.Error("Probe of a closed server returned no error")
	}
}

func checkProbeServerError(t *testing.T, c Case) {
	r := c.rig(t, func(cfg *Config) { cfg.FailAll = http.StatusInternalServerError })
	if _, err := probe(t, r); err == nil {
		t.Error("Probe of a server that answers 500 to everything returned no error")
	}
}

func checkProbeModelMissing(t *testing.T, c Case) {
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

func checkProbeMalformedMetrics(t *testing.T, c Case) {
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

func checkProbeEngineState(t *testing.T, c Case) {
	r := c.rig(t, func(cfg *Config) { cfg.Running, cfg.Waiting, cfg.KVCache = 3, 2, 0.25 })
	snap, err := probe(t, r)
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if c.RequestCounts {
		expectCounts(t, snap)
		return
	}
	if snap.RequestsRunning != nil || snap.RequestsWaiting != nil || snap.KVCacheUsage != nil || snap.MetricsRead {
		t.Errorf("an engine with no metrics must leave the counts unknown, not zero: %+v", snap)
	}
}

// expectCounts checks the figures the fake publishes: 3 running, 2 waiting, cache 0.25.
func expectCounts(t *testing.T, snap engine.Snapshot) {
	t.Helper()
	if snap.RequestsRunning == nil || *snap.RequestsRunning != 3 || snap.RequestsWaiting == nil || *snap.RequestsWaiting != 2 {
		t.Errorf("request counts = %v running, %v waiting; want 3 and 2", snap.RequestsRunning, snap.RequestsWaiting)
	}
	if snap.KVCacheUsage == nil || *snap.KVCacheUsage != 0.25 {
		t.Errorf("cache use = %v, want 0.25", snap.KVCacheUsage)
	}
}

// checkProbeSlow holds the probe's answer, waits until the server has the
// request, then cancels the caller: the probe must return an error, not hang.
func checkProbeSlow(t *testing.T, c Case) {
	r := c.rig(t, nil)
	release := r.fake.Hold(c.ProbePath)
	defer release()
	ctx, cancel := context.WithTimeout(context.Background(), safetyNet)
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

func checkLifecycle(t *testing.T, c Case) {
	if c.Lifecycle {
		checkLifecycleActs(t, c)
		return
	}
	r := c.rig(t, nil)
	ctx := context.Background()
	if err := r.adapter.Ready(ctx, r.spec, ConformanceModel); err != nil {
		t.Errorf("Ready: %v", err)
	}
	if err := r.adapter.Release(ctx, r.spec, ConformanceModel); err != nil {
		t.Errorf("Release: %v", err)
	}
	if reqs := r.fake.Requests(); len(reqs) != 0 {
		t.Errorf("a fixed-capacity adapter sent %v; it cannot load or unload, so it sends nothing", reqs)
	}
}

// checkLifecycleActs readies and releases a model that starts out not awake and
// reads the result back through Probe, the way the operator does.
func checkLifecycleActs(t *testing.T, c Case) {
	r := c.rig(t, func(cfg *Config) { cfg.Sleeping = true })
	ctx := context.Background()
	if err := r.adapter.Ready(ctx, r.spec, ConformanceModel); err != nil {
		t.Fatalf("Ready: %v", err)
	}
	expectState(t, r, engine.StateAwake)
	if err := r.adapter.Release(ctx, r.spec, ConformanceModel); err != nil {
		t.Fatalf("Release: %v", err)
	}
	if got := stateOf(t, r); got == engine.StateAwake {
		t.Errorf("model is still awake after Release")
	}
	if err := r.adapter.Ready(ctx, r.spec, "no-such-model"); err == nil {
		t.Error("Ready of a model the server does not have returned no error")
	}
}

func stateOf(t *testing.T, r rig) engine.ModelState {
	t.Helper()
	snap, err := probe(t, r)
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	return snap.ModelStates[ConformanceModel]
}

func expectState(t *testing.T, r rig, want engine.ModelState) {
	t.Helper()
	if got := stateOf(t, r); got != want {
		t.Errorf("model state = %q, want %q", got, want)
	}
}
