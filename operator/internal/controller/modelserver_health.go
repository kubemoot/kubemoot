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
	"math"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	aiv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/internal/engine"
)

// ollamaHealthMessage is the plain statement on an Ollama server: its API lists what is
// loaded, not how busy the engine is.
const ollamaHealthMessage = "Ollama's API reports no request counts, cache use or generation speed"

// minRateWindow is the least time between two readings that give a rate. The reconcile
// is not the only reader of an engine (a model switch probes it too), and a rate over a
// few milliseconds is noise, so a probe sooner than this after the last reading keeps
// that reading and its rate.
const minRateWindow = 5 * time.Second

// tokenReading is one reading of a server's generated-token counts, by endpoint, with
// the rate it gave against the reading before.
type tokenReading struct {
	counts map[string]float64
	at     time.Time
	rate   *float64
}

// tokenRate is the tokens per second the endpoints present in both readings generated
// in seconds. An endpoint missing from either reading, or whose count went down (the
// server restarted), is left out; nil when no endpoint can be compared.
func tokenRate(prev, cur map[string]float64, seconds float64) *float64 {
	if seconds <= 0 {
		return nil
	}
	var grown float64
	compared := false
	for endpoint, now := range cur {
		before, ok := prev[endpoint]
		if !ok || now < before {
			continue
		}
		grown += now - before
		compared = true
	}
	if !compared {
		return nil
	}
	rate := grown / seconds
	return &rate
}

// stampReading records when the engine's metrics were read, and the generation rate
// since the reading before. A probe that read no counts forgets the earlier reading,
// so a rate is never averaged across a gap.
func (r *ModelServerReconciler) stampReading(name string, snap engine.Snapshot, now time.Time) engine.Snapshot {
	if !snap.MetricsRead {
		r.forgetReading(name)
		return snap
	}
	snap.MetricsReadAt = now
	if len(snap.GenerationTokens) == 0 {
		r.forgetReading(name)
		return snap
	}
	r.readingsMu.Lock()
	defer r.readingsMu.Unlock()
	if r.readings == nil {
		r.readings = map[string]tokenReading{}
	}
	prev, ok := r.readings[name]
	if ok && now.Sub(prev.at) < minRateWindow {
		snap.GenerationTokensPerSecond = prev.rate
		return snap
	}
	var rate *float64
	if ok {
		rate = tokenRate(prev.counts, snap.GenerationTokens, now.Sub(prev.at).Seconds())
	}
	r.readings[name] = tokenReading{counts: snap.GenerationTokens, at: now, rate: rate}
	snap.GenerationTokensPerSecond = rate
	return snap
}

// forgetReading drops a server's earlier reading.
func (r *ModelServerReconciler) forgetReading(name string) {
	r.readingsMu.Lock()
	defer r.readingsMu.Unlock()
	delete(r.readings, name)
}

// healthOf is the health section for a ready server from its engine's snapshot. With
// the metrics read it carries the figures and their time; without, only the time the
// reads began to fail (kept from the earlier section while they keep failing), and no
// figure, since an old figure would read as current.
func healthOf(prev *aiv1alpha1.EngineHealth, snap engine.Snapshot, now time.Time) *aiv1alpha1.EngineHealth {
	if !snap.MetricsRead {
		since := metav1.NewTime(now)
		if prev != nil && prev.UnknownSince != nil {
			since = *prev.UnknownSince
		}
		return &aiv1alpha1.EngineHealth{UnknownSince: &since}
	}
	at := metav1.NewTime(now)
	h := &aiv1alpha1.EngineHealth{
		RequestsRunning: int32Of(snap.RequestsRunning),
		RequestsWaiting: int32Of(snap.RequestsWaiting),
		ObservedAt:      &at,
	}
	if snap.KVCacheUsage != nil {
		h.KVCacheUsagePercent = roundedInt32(*snap.KVCacheUsage * 100)
	}
	if snap.GenerationTokensPerSecond != nil {
		h.GenerationTokensPerSecond = roundedInt32(*snap.GenerationTokensPerSecond)
	}
	return h
}

// int32Of narrows an optional count; nil stays nil.
func int32Of(v *int) *int32 {
	if v == nil {
		return nil
	}
	return roundedInt32(float64(*v))
}

// roundedInt32 rounds v to the nearest whole number.
func roundedInt32(v float64) *int32 {
	n := int32(math.Round(v))
	return &n
}

// applyGenerationToState adds the figures only the health reading carries to the
// published state; each is absent when the engine did not report it.
func applyGenerationToState(state *ServerState, snap engine.Snapshot) {
	state.GenerationTokensPerSecond = snap.GenerationTokensPerSecond
	if !snap.MetricsReadAt.IsZero() {
		state.HealthReadAt = snap.MetricsReadAt.UTC().Format(time.RFC3339)
	}
}
