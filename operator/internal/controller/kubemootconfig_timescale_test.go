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
	"reflect"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/event"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

const (
	scaleAuto   = "auto"
	scaleHalf   = "0.5"
	speedPinned = "fixed-model"
	speedHuge   = "huge-model"
)

// speedServer is a vLLM ModelServer whose calibration measured the given generation speeds.
func speedServer(name string, ready bool, speeds map[string]int64) kubemootv1alpha1.ModelServer {
	p := kubemootv1alpha1.ModelServer{ObjectMeta: metav1.ObjectMeta{Name: name},
		Spec:   kubemootv1alpha1.ModelServerSpec{Type: kubemootv1alpha1.ServerTypeVLLM},
		Status: kubemootv1alpha1.ModelServerStatus{Ready: ready, Calibration: &kubemootv1alpha1.ServerCalibration{}}}
	for model, tps := range speeds {
		p.Spec.Servers = append(p.Spec.Servers, kubemootv1alpha1.VLLMServer{Model: model, Endpoint: "http://" + model})
		p.Status.Calibration.Models = append(p.Status.Calibration.Models, kubemootv1alpha1.ModelCalibration{
			Model: model, Fits: true, PromptTokensPerSecond: 1000, GenerateTokensPerSecond: tps})
	}
	return p
}

func TestAvailableGenerationSpeeds(t *testing.T) {
	fixed := speedServer("fixed", true, map[string]int64{speedPinned: 40, "extra": 900})
	off := false
	fixed.Spec.Swappable, fixed.Spec.PinnedModel = &off, speedPinned
	unmeasured := speedServer("unmeasured", true, nil)
	failed := speedServer("failed", true, map[string]int64{"broken": 50})
	failed.Status.Calibration.Models[0].Status = kubemootv1alpha1.ModelCalibrationFailed
	failed.Status.Calibration.Models[0].GenerateTokensPerSecond = 0
	spilled := speedServer("spilled", true, map[string]int64{speedHuge: 10})
	spilled.Status.Calibration.Models[0].Fits = false

	cases := []struct {
		name    string
		servers []kubemootv1alpha1.ModelServer
		want    []int64
	}{
		{"no servers", nil, []int64{}},
		{"a model counts once, at its fastest server", []kubemootv1alpha1.ModelServer{
			speedServer("a", true, map[string]int64{"m": 60}), speedServer("b", true, map[string]int64{"m": 100})}, []int64{100}},
		{"a server that is not ready has no speeds", []kubemootv1alpha1.ModelServer{
			speedServer("down", false, map[string]int64{"m": 60})}, []int64{}},
		{"a fixed server offers only its fixed model", []kubemootv1alpha1.ModelServer{fixed}, []int64{40}},
		{"a model that failed, spilled or was never measured has no speed", []kubemootv1alpha1.ModelServer{
			failed, spilled, unmeasured}, []int64{}},
		{"sorted", []kubemootv1alpha1.ModelServer{
			speedServer("a", true, map[string]int64{"x": 100, "y": 25, "z": 78})}, []int64{25, 78, 100}},
	}
	for _, c := range cases {
		if got := availableGenerationSpeeds(c.servers, nil); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func TestDeriveTimeScale(t *testing.T) {
	servers := []kubemootv1alpha1.ModelServer{speedServer("a", true, map[string]int64{"x": 39})}
	cases := []struct {
		name, spec    string
		reference     int32
		servers       []kubemootv1alpha1.ModelServer
		wantEffective string
		wantAuto      string
		wantNote      bool
	}{
		{"auto at half the reference speed", scaleAuto, 78, servers, "2", "2", false},
		{"auto with the default reference", scaleAuto, 0, servers, "2", "2", false},
		{"auto with no measured speed is 1 and says why", scaleAuto, 78, nil, "1", "1", true},
		{"a fixed scale stays and auto is still published", "3", 78, servers, "3", "2", false},
		{"an unset scale is 1", "", 78, servers, "1", "2", false},
		{"auto in other case", "Auto", 78, servers, "2", "2", false},
		{"a reference of 39 makes these models the reference", scaleAuto, 39, servers, "1", "1", false},
	}
	for _, c := range cases {
		cfg := &kubemootv1alpha1.KubemootConfig{Spec: kubemootv1alpha1.KubemootConfigSpec{TimeScale: c.spec, TimeScaleReference: c.reference}}
		got := deriveTimeScale(cfg, c.servers, nil)
		if got.effective != c.wantEffective || got.auto != c.wantAuto || (got.note != "") != c.wantNote {
			t.Errorf("%s: %+v, want effective %q auto %q note %v", c.name, got, c.wantEffective, c.wantAuto, c.wantNote)
		}
	}
}

func TestPublishTimeScaleReportsOnlyAChange(t *testing.T) {
	cfg := &kubemootv1alpha1.KubemootConfig{Spec: kubemootv1alpha1.KubemootConfigSpec{TimeScale: scaleAuto}}
	servers := []kubemootv1alpha1.ModelServer{speedServer("a", true, map[string]int64{"x": 39})}
	if !publishTimeScale(cfg, servers, nil) || cfg.Status.EffectiveTimeScale != "2" || cfg.Status.AutoTimeScale != "2" {
		t.Fatalf("first publish: %+v", cfg.Status)
	}
	if publishTimeScale(cfg, servers, nil) {
		t.Error("publishing the same values must report no change, so the status is not rewritten")
	}
	servers[0].Status.Calibration.Models[0].GenerateTokensPerSecond = 78
	if !publishTimeScale(cfg, servers, nil) || cfg.Status.EffectiveTimeScale != "1" {
		t.Errorf("a changed speed must change the scale: %+v", cfg.Status)
	}
	if !publishTimeScale(cfg, nil, nil) || cfg.Status.TimeScaleNote == "" {
		t.Errorf("no speed must publish 1 with a note: %+v", cfg.Status)
	}
}

func TestConfigCacheResolvesAutoFromThePublishedScale(t *testing.T) {
	cache := NewConfigCache()
	if got := cache.ResolveAutoTimeScale(scaleAuto); got != "1" {
		t.Errorf("before anything is published, auto is %q, want 1", got)
	}
	cache.Update(&kubemootv1alpha1.KubemootConfig{
		Spec:   kubemootv1alpha1.KubemootConfigSpec{TimeScale: scaleAuto},
		Status: kubemootv1alpha1.KubemootConfigStatus{AutoTimeScale: scaleTwoPointFive}})
	if got := cache.ResolveAutoTimeScale(scaleAuto); got != scaleTwoPointFive {
		t.Errorf("auto = %q, want the published 2.5", got)
	}
	if got := cache.ResolveAutoTimeScale("4"); got != "4" {
		t.Errorf("a number passes through, got %q", got)
	}
	if got := cache.GetFitnessTimeScale(); got != scaleTwoPointFive {
		t.Errorf("the fitness default of auto = %q, want 2.5", got)
	}
	var nilCache *ConfigCache
	if got := nilCache.ResolveAutoTimeScale(scaleAuto); got != "1" {
		t.Errorf("a nil cache resolves auto to %q, want 1", got)
	}
}

func TestSuiteAndRunResolveAutoOnce(t *testing.T) {
	cache := NewConfigCache()
	cache.Update(&kubemootv1alpha1.KubemootConfig{
		Spec:   kubemootv1alpha1.KubemootConfigSpec{Fitness: &kubemootv1alpha1.FitnessConfig{TimeScale: scaleAuto}},
		Status: kubemootv1alpha1.KubemootConfigStatus{AutoTimeScale: "3"}})
	suite := &kubemootv1alpha1.CrewFitnessSuite{}
	if got, err := (&CrewFitnessSuiteReconciler{ConfigCache: cache}).suiteTimeScale(suite); err != nil || got != "3" {
		t.Errorf("a suite on the fitness default of auto gets %q, %v; want 3", got, err)
	}
	own := &kubemootv1alpha1.CrewFitnessSuite{Spec: kubemootv1alpha1.CrewFitnessSuiteSpec{TimeScale: scaleAuto}}
	cache.Update(&kubemootv1alpha1.KubemootConfig{Status: kubemootv1alpha1.KubemootConfigStatus{AutoTimeScale: scaleHalf}})
	if got, err := (&CrewFitnessSuiteReconciler{ConfigCache: cache}).suiteTimeScale(own); err != nil || got != scaleHalf {
		t.Errorf("a suite that asks for auto gets %q, %v; want 0.5", got, err)
	}
	cf := &kubemootv1alpha1.CrewFitness{Spec: kubemootv1alpha1.CrewFitnessSpec{TimeScale: scaleAuto}}
	if got, err := (&CrewFitnessReconciler{ConfigCache: cache}).runnerTimeScale(cf); err != nil || got != scaleHalf {
		t.Errorf("a run that asks for auto gets %q, %v; want 0.5", got, err)
	}
}

func TestCalibratedSpeedsChangedWatchesOnlyWhatTheScaleRestsOn(t *testing.T) {
	before := speedServer("a", true, map[string]int64{"x": 39})
	same := *before.DeepCopy()
	same.Status.Message = "still ready"
	faster := *before.DeepCopy()
	faster.Status.Calibration.Models[0].GenerateTokensPerSecond = 78
	down := *before.DeepCopy()
	down.Status.Ready = false

	update := func(a, b *kubemootv1alpha1.ModelServer) bool {
		return calibratedSpeedsChanged.Update(event.UpdateEvent{ObjectOld: a, ObjectNew: b})
	}
	if update(&before, &same) {
		t.Error("a status change that leaves the speeds alone must not queue a derive")
	}
	if !update(&before, &faster) || !update(&before, &down) {
		t.Error("a new speed, or a server leaving, must queue a derive")
	}
	if !calibratedSpeedsChanged.Create(event.CreateEvent{Object: &before}) || !calibratedSpeedsChanged.Delete(event.DeleteEvent{Object: &before}) {
		t.Error("a server arriving or leaving must queue a derive")
	}
}
