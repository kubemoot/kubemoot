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

package vllm

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

const generationCounterPage = `# TYPE vllm:generation_tokens_total counter
vllm:generation_tokens_total{engine="0",model_name="qwen3:14b"} 1500.0
`

func TestProbeReadsTheGenerationCounterUnderEitherName(t *testing.T) {
	for name, page := range map[string]string{
		"with _total": generationCounterPage,
		"without":     "# TYPE vllm:generation_tokens counter\nvllm:generation_tokens{model_name=\"x\"} 1500\n",
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake(t, qwen14, false)
			f.metrics = page
			snap := probe(t, specOf(1, map[string]*fakeServer{qwen14: f}, qwen14))
			if got, ok := snap.GenerationTokens[f.URL]; !ok || got != 1500 {
				t.Errorf("GenerationTokens = %v, want 1500 for %s", snap.GenerationTokens, f.URL)
			}
			if !snap.MetricsRead {
				t.Error("a page that parsed is a read")
			}
		})
	}
}

func TestProbeCountsAReadPageWithoutTheFiguresAsRead(t *testing.T) {
	f := newFake(t, qwen14, false)
	f.metrics = "# TYPE process_cpu_seconds_total counter\nprocess_cpu_seconds_total 4.2\n"
	snap := probe(t, specOf(1, map[string]*fakeServer{qwen14: f}, qwen14))
	if !snap.MetricsRead {
		t.Error("a parsed page without vLLM metrics is still a read")
	}
	if snap.GenerationTokens != nil || snap.RequestsRunning != nil {
		t.Error("figures the page lacks stay unknown")
	}
}

func TestProbeCountsGarbageAndAbsentPagesAsNotRead(t *testing.T) {
	for name, page := range map[string]string{
		"garbage": "this is not { a metrics page\n\x00\xff",
		"absent":  "",
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake(t, qwen14, false)
			f.metrics = page
			snap := probe(t, specOf(1, map[string]*fakeServer{qwen14: f}, qwen14))
			if snap.MetricsRead {
				t.Error("an unreadable page is not a read")
			}
			if snap.RequestsRunning != nil || snap.GenerationTokens != nil {
				t.Error("no figures from an unreadable page")
			}
		})
	}
}

func TestProbeCountsATimedOutMetricsReadAsNotRead(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathMetrics {
			select {
			case <-release:
			case <-r.Context().Done():
			}
			return
		}
		if r.URL.Path == pathIsSleeping {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"` + qwen14 + `"}]}`))
	}))
	defer srv.Close()
	defer close(release)

	f := &fakeServer{Server: srv}
	client := &http.Client{Timeout: 100 * time.Millisecond}
	snap, err := New(client).Probe(context.Background(), specOf(1, map[string]*fakeServer{qwen14: f}, qwen14))
	if err != nil {
		t.Fatalf("a slow /metrics must not fail the probe: %v", err)
	}
	if snap.MetricsRead || snap.RequestsRunning != nil {
		t.Error("a timed-out read is not a read")
	}
}

func TestProbeKeepsEachServersGenerationCountApart(t *testing.T) {
	a := newFake(t, qwen14, false)
	a.metrics = generationCounterPage
	b := newFake(t, qwen8, false)
	b.metrics = "# TYPE vllm:generation_tokens_total counter\nvllm:generation_tokens_total 40\n"
	snap := probe(t, specOf(1, map[string]*fakeServer{qwen14: a, qwen8: b}, qwen14, qwen8))
	if len(snap.GenerationTokens) != 2 || snap.GenerationTokens[a.URL] != 1500 || snap.GenerationTokens[b.URL] != 40 {
		t.Errorf("GenerationTokens = %v, want one count per endpoint", snap.GenerationTokens)
	}
}

func TestProbeLeavesOutTheCountOfAServerThatReportsNone(t *testing.T) {
	a := newFake(t, qwen14, false)
	a.metrics = generationCounterPage
	b := newFake(t, qwen8, false)
	b.metrics = idleMetrics
	snap := probe(t, specOf(1, map[string]*fakeServer{qwen14: a, qwen8: b}, qwen14, qwen8))
	if _, ok := snap.GenerationTokens[b.URL]; ok || len(snap.GenerationTokens) != 1 {
		t.Errorf("GenerationTokens = %v, want only the server that reported", snap.GenerationTokens)
	}
}
