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

package controller

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	aiv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/internal/engine"
)

const metricsTestPath = "/metrics"

var healthEpoch = time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)

func floatPtr(v float64) *float64 { return &v }
func intPtr(v int) *int           { return &v }

func TestTokenRate(t *testing.T) {
	prev := map[string]float64{"a": 1000, "b": 500}
	cases := map[string]struct {
		cur     map[string]float64
		seconds float64
		want    *float64
	}{
		"grew":                          {map[string]float64{"a": 1500, "b": 500}, 10, floatPtr(50)},
		"both grew":                     {map[string]float64{"a": 1100, "b": 700}, 10, floatPtr(30)},
		"idle":                          {prev, 60, floatPtr(0)},
		"one restarted, one grew":       {map[string]float64{"a": 20, "b": 600}, 10, floatPtr(10)},
		"all restarted":                 {map[string]float64{"a": 20, "b": 10}, 10, nil},
		"one did not answer":            {map[string]float64{"a": 1300}, 10, floatPtr(30)},
		"one came back after a gap":     {map[string]float64{"a": 1100, "b": 600, "c": 99999}, 10, floatPtr(20)},
		"no endpoint in common":         {map[string]float64{"z": 5}, 10, nil},
		"no time passed":                {map[string]float64{"a": 1500}, 0, nil},
		"nothing reported this reading": {nil, 10, nil},
	}
	for name, tc := range cases {
		got := tokenRate(prev, tc.cur, tc.seconds)
		if (got == nil) != (tc.want == nil) || (got != nil && *got != *tc.want) {
			t.Errorf("%s: got %v, want %v", name, got, tc.want)
		}
	}
}

func counts(total float64) map[string]float64 { return map[string]float64{idxEndpointA: total} }

func TestStampReadingGivesARateFromTwoReadingsAndForgetsAcrossAGap(t *testing.T) {
	r := &ModelServerReconciler{}
	read := func(total float64, at time.Time) engine.Snapshot {
		return r.stampReading("s", engine.Snapshot{MetricsRead: true, GenerationTokens: counts(total)}, at)
	}
	if first := read(100, healthEpoch); first.GenerationTokensPerSecond != nil || !first.MetricsReadAt.Equal(healthEpoch) {
		t.Errorf("first reading: %+v", first)
	}
	second := read(400, healthEpoch.Add(30*time.Second))
	if second.GenerationTokensPerSecond == nil || *second.GenerationTokensPerSecond != 10 {
		t.Fatalf("second reading rate = %v, want 10", second.GenerationTokensPerSecond)
	}
	if gap := r.stampReading("s", engine.Snapshot{}, healthEpoch.Add(time.Minute)); gap.GenerationTokensPerSecond != nil || !gap.MetricsReadAt.IsZero() {
		t.Errorf("a probe without metrics stamps nothing: %+v", gap)
	}
	if after := read(900, healthEpoch.Add(2*time.Minute)); after.GenerationTokensPerSecond != nil {
		t.Errorf("a rate must not span a failed read, got %v", *after.GenerationTokensPerSecond)
	}
}

func TestStampReadingKeepsTheLastRateForAProbeSoonAfter(t *testing.T) {
	r := &ModelServerReconciler{}
	read := func(total float64, at time.Time) engine.Snapshot {
		return r.stampReading("s", engine.Snapshot{MetricsRead: true, GenerationTokens: counts(total)}, at)
	}
	read(100, healthEpoch)
	rated := read(400, healthEpoch.Add(30*time.Second))
	soon := read(410, healthEpoch.Add(30*time.Second+time.Millisecond))
	if soon.GenerationTokensPerSecond == nil || *soon.GenerationTokensPerSecond != *rated.GenerationTokensPerSecond {
		t.Errorf("a probe a millisecond later must not publish a rate over that millisecond: %v", soon.GenerationTokensPerSecond)
	}
	later := read(700, healthEpoch.Add(60*time.Second))
	if later.GenerationTokensPerSecond == nil || *later.GenerationTokensPerSecond != 10 {
		t.Errorf("the next real reading compares with the last kept one: %v", later.GenerationTokensPerSecond)
	}
}

func TestStampReadingIsSafeAcrossConcurrentProbesAndForgetting(t *testing.T) {
	r := &ModelServerReconciler{}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				r.stampReading("s", engine.Snapshot{MetricsRead: true, GenerationTokens: counts(float64(j))}, healthEpoch.Add(time.Duration(j)*time.Minute))
				r.forgetReading("s")
			}
		}()
	}
	wg.Wait()
}

func TestHealthOfAReadingCarriesTheFiguresAndTheirTime(t *testing.T) {
	snap := engine.Snapshot{
		MetricsRead: true, RequestsRunning: intPtr(3), RequestsWaiting: intPtr(2),
		KVCacheUsage: floatPtr(0.256), GenerationTokensPerSecond: floatPtr(41.6),
	}
	h := healthOf(nil, snap, healthEpoch)
	if *h.RequestsRunning != 3 || *h.RequestsWaiting != 2 || *h.KVCacheUsagePercent != 26 || *h.GenerationTokensPerSecond != 42 {
		t.Errorf("figures = %+v", h)
	}
	if h.ObservedAt == nil || !h.ObservedAt.Time.Equal(healthEpoch) || h.UnknownSince != nil {
		t.Errorf("times = %+v", h)
	}
}

func TestHealthOfAMissingMetricLeavesOnlyThatFigureOut(t *testing.T) {
	h := healthOf(nil, engine.Snapshot{MetricsRead: true, RequestsRunning: intPtr(0)}, healthEpoch)
	if h.RequestsRunning == nil || *h.RequestsRunning != 0 {
		t.Error("a reported 0 stays 0")
	}
	if h.RequestsWaiting != nil || h.KVCacheUsagePercent != nil || h.GenerationTokensPerSecond != nil {
		t.Errorf("a metric the page lacks must be absent, not 0: %+v", h)
	}
	if h.ObservedAt == nil || h.UnknownSince != nil {
		t.Error("the page was read")
	}
}

func TestHealthOfAFailedReadIsUnknownSinceTheFirstFailure(t *testing.T) {
	good := healthOf(nil, engine.Snapshot{MetricsRead: true, RequestsRunning: intPtr(5)}, healthEpoch)
	first := healthOf(good, engine.Snapshot{}, healthEpoch.Add(time.Minute))
	if first.UnknownSince == nil || !first.UnknownSince.Time.Equal(healthEpoch.Add(time.Minute)) {
		t.Fatalf("unknown since = %v, want the first failed read", first.UnknownSince)
	}
	if first.RequestsRunning != nil || first.ObservedAt != nil {
		t.Errorf("an old figure must not read as current: %+v", first)
	}
	again := healthOf(first, engine.Snapshot{}, healthEpoch.Add(10*time.Minute))
	if !again.UnknownSince.Time.Equal(healthEpoch.Add(time.Minute)) {
		t.Errorf("unknown since moved to %v while the reads kept failing", again.UnknownSince)
	}
	back := healthOf(again, engine.Snapshot{MetricsRead: true}, healthEpoch.Add(11*time.Minute))
	if back.UnknownSince != nil || back.ObservedAt == nil {
		t.Errorf("a good read clears unknown: %+v", back)
	}
}

func TestApplyGenerationToState(t *testing.T) {
	var state ServerState
	applyGenerationToState(&state, engine.Snapshot{})
	if state.GenerationTokensPerSecond != nil || state.HealthReadAt != "" {
		t.Errorf("no reading publishes nothing: %+v", state)
	}
	applyGenerationToState(&state, engine.Snapshot{MetricsReadAt: healthEpoch, GenerationTokensPerSecond: floatPtr(7)})
	if *state.GenerationTokensPerSecond != 7 || state.HealthReadAt != "2026-11-29T12:00:00Z" {
		t.Errorf("state = %+v", state)
	}
}

// metricsVLLM is a vLLM server whose /metrics page the test sets; page "" answers 404.
func metricsVLLM(t *testing.T, page *atomic.Value) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case healthPath:
		case vllmModelsPath:
			_, _ = w.Write([]byte(`{"data":[{"id":"` + vllmModel14 + `"}]}`))
		case sleepingPath:
			_, _ = w.Write([]byte(`{"is_sleeping":false}`))
		case metricsTestPath:
			if body := page.Load().(string); body != "" {
				_, _ = w.Write([]byte(body))
				return
			}
			http.NotFound(w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// healthRig is a ready vLLM ModelServer over a fake client with a state store, and the
// metrics page its engine serves, which a test replaces.
type healthRig struct {
	t    *testing.T
	r    *ModelServerReconciler
	cli  client.Client
	kv   *memKV
	page *atomic.Value
	key  client.ObjectKey
}

func newHealthRig(t *testing.T, metrics string) *healthRig {
	t.Helper()
	page := &atomic.Value{}
	page.Store(metrics)
	roots := servedRoots{8000: metricsVLLM(t, page)}
	p := refServer()
	scheme := refScheme(t)
	cli := fake.NewClientBuilder().WithScheme(scheme).WithObjects(p, refService1(8000), refSlice(true)).WithStatusSubresource(p).Build()
	kv := newMemKV()
	r := &ModelServerReconciler{Client: cli, Scheme: scheme, ConfigCache: NewConfigCache(), HTTPClient: roots.client(), StateStore: kv}
	return &healthRig{t: t, r: r, cli: cli, kv: kv, page: page, key: client.ObjectKeyFromObject(p)}
}

func (h *healthRig) reconcile() *aiv1alpha1.ModelServer {
	h.t.Helper()
	if _, err := h.r.Reconcile(context.Background(), ctrl.Request{NamespacedName: h.key}); err != nil {
		h.t.Fatal(err)
	}
	got := &aiv1alpha1.ModelServer{}
	if err := h.cli.Get(context.Background(), h.key, got); err != nil {
		h.t.Fatal(err)
	}
	return got
}

func (h *healthRig) state() ServerState {
	h.t.Helper()
	raw, err := h.kv.GetKVValue(ServerStateBucket, h.key.Name)
	if err != nil {
		h.t.Fatal(err)
	}
	var state ServerState
	if err := json.Unmarshal(raw, &state); err != nil {
		h.t.Fatal(err)
	}
	return state
}

const goodMetricsPage = "# TYPE vllm:num_requests_running gauge\nvllm:num_requests_running 4\n" +
	"# TYPE vllm:num_requests_waiting gauge\nvllm:num_requests_waiting 1\n" +
	"# TYPE vllm:kv_cache_usage_perc gauge\nvllm:kv_cache_usage_perc 0.5\n" +
	"# TYPE vllm:generation_tokens_total counter\nvllm:generation_tokens_total 100\n"

func TestReadyVLLMServerPublishesHealthOnStatusAndInTheState(t *testing.T) {
	rig := newHealthRig(t, goodMetricsPage)
	got := rig.reconcile()
	h := got.Status.Health
	if !got.Status.Ready || h == nil {
		t.Fatalf("ready %v health %+v", got.Status.Ready, h)
	}
	if got := []int32{*h.RequestsRunning, *h.RequestsWaiting, *h.KVCacheUsagePercent}; !slices.Equal(got, []int32{4, 1, 50}) {
		t.Errorf("figures = %v", got)
	}
	if h.GenerationTokensPerSecond != nil || h.ObservedAt == nil {
		t.Errorf("the first reading has no speed yet: %+v", h)
	}
	state := rig.state()
	if got := []float64{float64(*state.RequestsRunning), *state.KVCacheUsage}; !slices.Equal(got, []float64{4, 0.5}) {
		t.Errorf("published state = %v", got)
	}
	if state.HealthReadAt == "" {
		t.Error("the state names when the metrics were read")
	}
}

func TestUnreadableMetricsLeaveTheServerReadyWithUnknownHealth(t *testing.T) {
	rig := newHealthRig(t, goodMetricsPage)
	rig.reconcile()
	rig.page.Store("")
	got := rig.reconcile()
	if !got.Status.Ready || got.Status.Phase != phaseReady {
		t.Fatalf("an unreadable metrics page must not fail the server: %q", got.Status.Phase)
	}
	if h := got.Status.Health; h == nil || h.UnknownSince == nil || h.RequestsRunning != nil {
		t.Errorf("health = %+v, want unknown", h)
	}
	if state := rig.state(); state.RequestsRunning != nil || state.HealthReadAt != "" {
		t.Errorf("an unread engine publishes no figures: %+v", state)
	}
}

func TestOllamaHealthSaysPlainlyWhatItDoesNotReport(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/version" {
			_, _ = w.Write([]byte(`{"version":"0.1.0"}`))
			return
		}
		_, _ = w.Write([]byte(`{"models":[]}`))
	}))
	defer srv.Close()
	p := &aiv1alpha1.ModelServer{
		ObjectMeta: metav1.ObjectMeta{Name: candServer, Namespace: testNS1},
		Spec:       aiv1alpha1.ModelServerSpec{Type: aiv1alpha1.ServerTypeOllama, Endpoint: srv.URL},
	}
	scheme := refScheme(t)
	cli := fake.NewClientBuilder().WithScheme(scheme).WithObjects(p).WithStatusSubresource(p).Build()
	r := &ModelServerReconciler{Client: cli, Scheme: scheme, ConfigCache: NewConfigCache(), HTTPClient: srv.Client()}
	if _, err := r.Reconcile(context.Background(), ctrl.Request{NamespacedName: client.ObjectKeyFromObject(p)}); err != nil {
		t.Fatal(err)
	}
	got := &aiv1alpha1.ModelServer{}
	if err := cli.Get(context.Background(), client.ObjectKeyFromObject(p), got); err != nil {
		t.Fatal(err)
	}
	h := got.Status.Health
	if h == nil || h.Message != ollamaHealthMessage || h.RequestsRunning != nil || h.ObservedAt != nil {
		t.Errorf("health = %+v", h)
	}
}
