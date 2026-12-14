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

package engine_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	aiv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/internal/engine"
	"github.com/kubemoot/kubemoot/operator/internal/engine/enginetest"
)

// probeWrap changes what an adapter's Probe returns.
type probeWrap struct {
	engine.Adapter
	probe func(ctx context.Context, spec aiv1alpha1.ModelServerSpec, inner engine.Adapter) (engine.Snapshot, error)
}

func (p probeWrap) Probe(ctx context.Context, spec aiv1alpha1.ModelServerSpec) (engine.Snapshot, error) {
	return p.probe(ctx, spec, p.Adapter)
}

func wrapProbe(base engine.Factory, probe func(context.Context, aiv1alpha1.ModelServerSpec, engine.Adapter) (engine.Snapshot, error)) engine.Factory {
	return func(c *http.Client) engine.Adapter { return probeWrap{Adapter: base(c), probe: probe} }
}

// readyCaller is a fixed-capacity adapter that wrongly calls the server in Ready.
type readyCaller struct {
	engine.Adapter
	client *http.Client
}

func (r readyCaller) Ready(ctx context.Context, spec aiv1alpha1.ModelServerSpec, _ string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, spec.Endpoint+"/v1/models", nil)
	if err != nil {
		return err
	}
	resp, err := r.client.Do(req)
	if err != nil {
		return err
	}
	return resp.Body.Close()
}

// zeroCounts reports a count of zero for what the engine did not report.
func zeroCounts(ctx context.Context, spec aiv1alpha1.ModelServerSpec, inner engine.Adapter) (engine.Snapshot, error) {
	snap, err := inner.Probe(ctx, spec)
	zero, zeroF := 0, 0.0
	if snap.RequestsRunning == nil {
		snap.RequestsRunning, snap.RequestsWaiting, snap.KVCacheUsage = &zero, &zero, &zeroF
	}
	return snap, err
}

// awakeWhateverTheServerHas reports the asked-for model awake even when the server lacks it.
func awakeWhateverTheServerHas(ctx context.Context, spec aiv1alpha1.ModelServerSpec, inner engine.Adapter) (engine.Snapshot, error) {
	snap, err := inner.Probe(ctx, spec)
	snap.ModelStates = map[string]engine.ModelState{enginetest.ConformanceModel: engine.StateAwake}
	return snap, err
}

// ignoresTheCaller probes with a context that never ends.
func ignoresTheCaller(_ context.Context, spec aiv1alpha1.ModelServerSpec, inner engine.Adapter) (engine.Snapshot, error) {
	return inner.Probe(context.Background(), spec)
}

func emptySnapshot(context.Context, aiv1alpha1.ModelServerSpec, engine.Adapter) (engine.Snapshot, error) {
	return engine.Snapshot{}, nil
}

// postsWhileProbing changes the server during a probe.
func postsWhileProbing(ctx context.Context, spec aiv1alpha1.ModelServerSpec, inner engine.Adapter) (engine.Snapshot, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, spec.Endpoint+"/sleep", nil)
	if err == nil {
		if resp, doErr := http.DefaultClient.Do(req); doErr == nil {
			_ = resp.Body.Close()
		}
	}
	return inner.Probe(ctx, spec)
}

// broken is a conformance case that is wrong in one way, the check that must catch
// it, and the reason the check gives.
type broken struct {
	name   string
	c      enginetest.Case
	check  string
	reason string
}

func brokenAdapters() []broken {
	withFactory := func(c enginetest.Case, f engine.Factory) enginetest.Case { c.Factory = f; return c }
	slow := withFactory(opaqueCase(), wrapProbe(enginetest.NewOpaque, ignoresTheCaller))
	slow.Patience = 300 * time.Millisecond
	fixedCalls := withFactory(opaqueCase(), func(c *http.Client) engine.Adapter {
		return readyCaller{Adapter: enginetest.NewOpaque(c), client: c}
	})
	lifecycleDeclared, countsDeclared := opaqueCase(), opaqueCase()
	lifecycleDeclared.Lifecycle, countsDeclared.RequestCounts = true, true
	noLifecycleDeclared, noCountsDeclared := vllmCase(), vllmCase()
	noLifecycleDeclared.Lifecycle, noCountsDeclared.RequestCounts = false, false
	return []broken{
		{"zero counts on malformed metrics", withFactory(vllmCase(), wrapProbe(vllmCase().Factory, zeroCounts)),
			enginetest.CheckMalformedMetrics, "malformed metrics produced figures"},
		{"a missing model reported awake", withFactory(opaqueCase(), wrapProbe(enginetest.NewOpaque, awakeWhateverTheServerHas)),
			enginetest.CheckModelMissing, "is reported"},
		{"a probe that ignores the caller's context", slow, enginetest.CheckSlowResponse, "did not return after the caller gave up"},
		{"a fixed-capacity adapter that calls the server in Ready", fixedCalls, enginetest.CheckLifecycle, "sends nothing"},
		{"an empty snapshot", withFactory(opaqueCase(), wrapProbe(enginetest.NewOpaque, emptySnapshot)),
			enginetest.CheckListsModel, "does not name"},
		{"a probe that changes the server", withFactory(opaqueCase(), wrapProbe(enginetest.NewOpaque, postsWhileProbing)),
			enginetest.CheckReadOnlyProbe, "must not change the server"},
		{"a case that declares Lifecycle for a fixed-capacity adapter", lifecycleDeclared, enginetest.CheckLifecycle, "still awake"},
		{"a case that declares RequestCounts for an adapter with none", countsDeclared, enginetest.CheckEngineState, "request counts"},
		{"a case that denies Lifecycle for an adapter that acts", noLifecycleDeclared, enginetest.CheckLifecycle, "Ready: no vLLM server serves"},
		{"a case that denies RequestCounts for an adapter that reads them", noCountsDeclared, enginetest.CheckEngineState, "must leave the counts unknown"},
	}
}

// TestConformanceRejectsBrokenAdapters proves the suite can fail: each adapter or
// case below is wrong in one way, and the check meant to catch it reports that reason.
func TestConformanceRejectsBrokenAdapters(t *testing.T) {
	for _, b := range brokenAdapters() {
		t.Run(b.name, func(t *testing.T) {
			got := enginetest.Failures(t, b.c, b.check)
			if got == "" {
				t.Fatalf("check %q passed an adapter that is wrong: %s", b.check, b.name)
			}
			if !strings.Contains(got, b.reason) {
				t.Errorf("check %q failed for another reason than %q:\n%s", b.check, b.reason, got)
			}
		})
	}
}

// TestFailuresPassesACorrectAdapter checks the harness itself: a correct adapter reports no failure.
func TestFailuresPassesACorrectAdapter(t *testing.T) {
	if got := enginetest.Failures(t, opaqueCase(), enginetest.CheckListsModel); got != "" {
		t.Errorf("a correct adapter failed: %s", got)
	}
}
