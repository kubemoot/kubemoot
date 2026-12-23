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
	"slices"
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	aiv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

const costsPrefix = "costs/"

func measuredModel(name string, loadMs, generate int64) aiv1alpha1.ModelCalibration {
	return aiv1alpha1.ModelCalibration{Model: name, Fits: true, LoadMs: loadMs,
		PromptTokensPerSecond: 900, GenerateTokensPerSecond: generate}
}

func calServerWith(models ...aiv1alpha1.ModelCalibration) *aiv1alpha1.ModelServer {
	cal := calibrated("0.12.0")
	cal.Models = models
	return calServer(cal, "0.12.0")
}

// A server that has measured speeds and load times for every bound model asks for nothing; a
// model the calibration answered without a generation speed, or (when its models are switched)
// without a load time, is a gap that asks for a calibration, so the first question never meets
// an empty scheduler.
func TestNeedOf_aModelWithoutASpeedOrALoadTimeNeedsMeasuring(t *testing.T) {
	bound := []string{calTestModelA, calTestModelB}
	cases := []struct {
		name    string
		p       *aiv1alpha1.ModelServer
		wantKey string
		inWords string
	}{
		{"both measured", calServerWith(measuredModel(calTestModelA, 5_000, 50), measuredModel(calTestModelB, 4_000, 90)), "", ""},
		{"no generation speed", calServerWith(measuredModel(calTestModelA, 5_000, 0), measuredModel(calTestModelB, 4_000, 90)),
			costsPrefix, calTestModelA},
		{"no prompt speed", calServerWith(withPrompt(measuredModel(calTestModelA, 5_000, 50), 0), measuredModel(calTestModelB, 4_000, 90)),
			costsPrefix, calTestModelA},
		{"no load time on a swappable server", calServerWith(measuredModel(calTestModelA, 5_000, 50), measuredModel(calTestModelB, 0, 90)),
			costsPrefix, calTestModelB},
	}
	for _, c := range cases {
		got := needOf(c.p, bound)
		if !strings.HasPrefix(got.Key, c.wantKey) || (c.wantKey == "" && got.Key != "") {
			t.Errorf("%s: key %q, want prefix %q", c.name, got.Key, c.wantKey)
		}
		if !strings.Contains(got.Reason, c.inWords) {
			t.Errorf("%s: reason %q, want %q", c.name, got.Reason, c.inWords)
		}
	}
}

func withPrompt(m aiv1alpha1.ModelCalibration, tps int64) aiv1alpha1.ModelCalibration {
	m.PromptTokensPerSecond = tps
	return m
}

// A fixed server never switches its model, so a missing load time is no gap; a missing speed still is.
func TestUnmeasuredCosts_aFixedServerNeedsNoLoadTime(t *testing.T) {
	off := false
	fixed := calServerWith(measuredModel(calTestModelA, 0, 50))
	fixed.Spec.Swappable = &off
	if got := unmeasuredCosts(fixed, []string{calTestModelA}); got != nil {
		t.Errorf("a fixed server's load time is not needed, got gaps %v", got)
	}
	noSpeed := calServerWith(measuredModel(calTestModelA, 0, 0))
	noSpeed.Spec.Swappable = &off
	if got := unmeasuredCosts(noSpeed, []string{calTestModelA}); !slices.Equal(got, []string{calTestModelA}) {
		t.Errorf("a fixed server still needs a speed, got %v", got)
	}
}

// Only a model that was measured and fits can have a gap: a skipped or failed model, one that
// does not fit, one not bound to the server, and a server never calibrated are answered elsewhere.
func TestUnmeasuredCosts_onlyMeasuredFittingBoundModelsCount(t *testing.T) {
	doesNotFit := measuredModel("big:70b", 0, 0)
	doesNotFit.Fits = false
	skipped := skippedModel()
	failed := failedModel()
	p := calServerWith(doesNotFit, skipped, failed, measuredModel("unbound:1b", 0, 0))
	if got := unmeasuredCosts(p, []string{"big:70b", calEmbedModel, calBrokenModel}); got != nil {
		t.Errorf("gaps = %v, want none", got)
	}
	if got := unmeasuredCosts(calServer(nil, ""), []string{calTestModelA}); got != nil {
		t.Errorf("a server never calibrated has no gaps, only a need to be calibrated: %v", got)
	}
	dup := calServerWith(measuredModel(calTestModelA, 0, 0), measuredModel(calTestModelA, 0, 0), measuredModel(calTestModelB, 0, 0))
	if got := unmeasuredCosts(dup, []string{calTestModelB, calTestModelA}); !slices.Equal(got, []string{calTestModelB, calTestModelA}) {
		t.Errorf("gaps must be sorted and once each: %v", got)
	}
}

// A gap is asked once. When the run pauses because crew calls hold the server it is asked again
// only once the server is idle, so a calibration never takes a model a crew is using.
func TestShouldAsk_aGapIsAskedOnceAndResumesOnlyWhenIdle(t *testing.T) {
	p := calServerWith(measuredModel(calTestModelA, 5_000, 0))
	need := needOf(p, []string{calTestModelA})
	idle := func(v bool) func() (bool, error) { return func() (bool, error) { return v, nil } }

	if ask, _ := shouldAsk(p, need, idle(false)); !ask {
		t.Error("a new gap is asked")
	}
	now := metav1.Now()
	p.Status.CalibrationRequest = &aiv1alpha1.CalibrationRequest{Key: need.Key, RequestedAt: metav1.NewTime(now.Add(-60e9))}
	if ask, _ := shouldAsk(p, need, idle(true)); ask {
		t.Error("the same gap is not asked again while the run has not paused")
	}
	p.Status.Calibration.Phase = calibrationPhaseWaiting
	p.Status.Calibration.UpdatedAt = &now
	if ask, _ := shouldAsk(p, need, idle(false)); ask {
		t.Error("a paused run does not resume while crew calls hold the server")
	}
	if ask, _ := shouldAsk(p, need, idle(true)); !ask {
		t.Error("a paused run resumes once the server is idle")
	}
}

// contextServer is a server calibrated with one context window that now serves the model with another.
func contextServer(engine aiv1alpha1.ServerType, measured, served int) *aiv1alpha1.ModelServer {
	m := measuredModel(calTestModelA, 5_000, 50)
	m.ContextLength = measured
	p := calServerWith(m)
	p.Spec.Type = engine
	p.Status.Models = []aiv1alpha1.CatalogModel{{Name: calTestModelA, ContextLength: served}}
	return p
}

// A vLLM server that serves its model with another context window than it was calibrated with is
// measured again; a window nobody reported, an unbound model and another engine ask for nothing.
func TestNeedOf_aChangedContextWindowNeedsMeasuring(t *testing.T) {
	bound := []string{calTestModelA}
	cases := []struct {
		name  string
		p     *aiv1alpha1.ModelServer
		bound []string
		want  string
	}{
		{"changed", contextServer(aiv1alpha1.ServerTypeVLLM, 16384, 32768), bound, "from 16384 to 32768 tokens"},
		{"the same", contextServer(aiv1alpha1.ServerTypeVLLM, 32768, 32768), bound, ""},
		{"window not measured", contextServer(aiv1alpha1.ServerTypeVLLM, 0, 32768), bound, ""},
		{"window not reported", contextServer(aiv1alpha1.ServerTypeVLLM, 16384, 0), bound, ""},
		{"model not bound", contextServer(aiv1alpha1.ServerTypeVLLM, 16384, 32768), nil, ""},
		{"ollama sizes the window as it loads", contextServer(aiv1alpha1.ServerTypeOllama, 16384, 32768), bound, ""},
	}
	for _, c := range cases {
		got := needOf(c.p, c.bound)
		if (c.want == "") != (got.Key == "") || !strings.Contains(got.Reason, c.want) {
			t.Errorf("%s: need = %+v, want a reason with %q", c.name, got, c.want)
		}
	}
	changed := needOf(contextServer(aiv1alpha1.ServerTypeVLLM, 16384, 32768), bound)
	if restorable(changed) {
		t.Error("a changed window is measured, not answered from an earlier measurement")
	}
}

// A Model may declare another window than its engine serves, so the need for its window never
// clears; a model bound later must still be asked for.
func TestNeedOf_aContextWindowThatNeverMatchesHidesNoOtherNeed(t *testing.T) {
	p := contextServer(aiv1alpha1.ServerTypeVLLM, 32768, 16384)
	need := needOf(p, []string{calTestModelA})
	p.Status.CalibrationRequest = &aiv1alpha1.CalibrationRequest{Key: need.Key, RequestedAt: metav1.Now()}
	if ask, _ := shouldAsk(p, need, func() (bool, error) { return true, nil }); ask {
		t.Error("the same window is asked for once")
	}
	if got := needOf(p, []string{calTestModelA, calTestModelB}); !strings.HasPrefix(got.Key, "models/") {
		t.Errorf("key = %q, want the unmeasured model first", got.Key)
	}
}
