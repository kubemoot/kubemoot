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
	"errors"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	aiv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/pkg/bus"
	"github.com/kubemoot/kubemoot/operator/pkg/calibrationstore"
)

const (
	memOldEngine = "0.11.0"
	memEngine    = "0.12.0"
	memEngineKey = "engine"
	memBuildA    = "hf:qwen/qwen3-8b@r1"
	memBuildB    = "hf:meta/llama-3b@r2"
	memGPU5      = "NVIDIA GeForce RTX 5090"
	memGPU4      = "NVIDIA GeForce RTX 4090"
)

// memoryFake is the calibration store in memory.
type memoryFake struct {
	entries map[string]bus.ModelCalibration
	records []calibrationstore.Sample
	getErr  error
}

func newMemoryFake() *memoryFake { return &memoryFake{entries: map[string]bus.ModelCalibration{}} }

func (m *memoryFake) Get(build, class string) (bus.ModelCalibration, bool, error) {
	if m.getErr != nil {
		return bus.ModelCalibration{}, false, m.getErr
	}
	e, ok := m.entries[bus.CalibrationKey(build, class)]
	return e, ok, nil
}

func (m *memoryFake) Record(s calibrationstore.Sample) error {
	m.records = append(m.records, s)
	m.entries[bus.CalibrationKey(s.Build, s.Class)] = bus.ModelCalibration{Build: s.Build, Class: s.Class,
		LoadSeconds: s.LoadSeconds, GenerationTokensPerSecond: s.GenerationTokensPerSecond,
		PromptTokensPerSecond: s.PromptTokensPerSecond, Count: 1, LastUpdated: time.Now().UnixMilli()}
	return nil
}

// memServer is a ready server on an accelerator that serves two builds and was never calibrated.
func memServer(gpu string, mib int64) *aiv1alpha1.ModelServer {
	p := calServer(nil, memEngine)
	p.Status.Capacity = &aiv1alpha1.DiscoveredCapacity{AcceleratorModel: gpu, AcceleratorMemoryTotalMiB: mib}
	p.Status.Models = []aiv1alpha1.CatalogModel{
		{Name: calTestModelA, Present: true, Build: &aiv1alpha1.ModelBuild{ID: memBuildA}},
		{Name: calTestModelB, Present: true, Build: &aiv1alpha1.ModelBuild{ID: memBuildB}},
	}
	return p
}

func memReconciler(t *testing.T, cal Calibrator, mem calibrationMemory, p *aiv1alpha1.ModelServer) *ModelServerReconciler {
	t.Helper()
	scheme := agentReconcileScheme(t)
	cli := fake.NewClientBuilder().WithScheme(scheme).WithObjects(p).WithStatusSubresource(p).Build()
	return &ModelServerReconciler{Client: cli, Scheme: scheme, Calibration: cal, CalibrationMemory: mem}
}

func storedEntry(mem *memoryFake, build string, loadSeconds float64, gen int64) {
	class := calibrationstore.Class(memGPU5, 32607)
	mem.entries[bus.CalibrationKey(build, class)] = bus.ModelCalibration{Build: build, Class: class,
		EngineVersion: memEngine, LoadSeconds: loadSeconds, GenerationTokensPerSecond: gen, PromptTokensPerSecond: 3000,
		Count: 2, LastUpdated: 1_700_000_000_000}
}

// A server that returns with the same builds on the same accelerator class is not calibrated:
// its status shows the stored figures as its own results and the run is Calibrated.
func TestAReturningServerOfTheSameClassIsNotCalibrated(t *testing.T) {
	mem := newMemoryFake()
	storedEntry(mem, memBuildA, 50, 78)
	storedEntry(mem, memBuildB, 4, 200)
	p := memServer(memGPU5, 32607)
	cal := &fakeCalibrator{}
	r := memReconciler(t, cal, mem, p)

	r.requestCalibration(context.Background(), p)

	if len(cal.started) != 0 {
		t.Fatalf("a returning server was calibrated: %v", cal.started)
	}
	checkRestored(t, p.Status.Calibration)
	if need := needOf(p, []string{calTestModelA, calTestModelB}); need.Key != "" {
		t.Errorf("a restored server needs nothing more: %+v", need)
	}
	if len(mem.records) != 0 {
		t.Errorf("a restored result is not a measurement and is never written back: %v", mem.records)
	}
}

func checkRestored(t *testing.T, c *aiv1alpha1.ServerCalibration) {
	t.Helper()
	if c == nil || c.Phase != calibrationPhaseCalibrated || c.CompletedAt == nil || len(c.Models) != 2 {
		t.Fatalf("calibration = %+v", c)
	}
	for _, m := range c.Models {
		if m.Model == calTestModelA {
			checkRestoredFigures(t, m)
		}
	}
}

func checkRestoredFigures(t *testing.T, m aiv1alpha1.ModelCalibration) {
	t.Helper()
	got := [4]int64{m.LoadMs, m.GenerateTokensPerSecond, m.PromptTokensPerSecond, 0}
	if !m.Fits || got != [4]int64{50_000, 78, 3000, 0} || m.Reason != restoredNote {
		t.Errorf("the status must show the stored figures as its own: %+v", m)
	}
}

// Another class of accelerator is another measurement, even for the same build.
func TestADifferentClassIsCalibrated(t *testing.T) {
	mem := newMemoryFake()
	storedEntry(mem, memBuildA, 50, 78)
	storedEntry(mem, memBuildB, 4, 200)
	for name, p := range map[string]*aiv1alpha1.ModelServer{
		"another product": memServer(memGPU4, 32607),
		"another memory":  memServer(memGPU5, 24564),
		"no class":        memServer("", 0),
	} {
		cal := &fakeCalibrator{}
		memReconciler(t, cal, mem, p).requestCalibration(context.Background(), p)
		if len(cal.started) != 1 {
			t.Errorf("%s: started %v, want a calibration", name, cal.started)
		}
	}
}

// One model without an entry means the server is measured; the calibration measures all it needs.
func TestAServerWithAModelNoOneMeasuredIsCalibrated(t *testing.T) {
	mem := newMemoryFake()
	storedEntry(mem, memBuildA, 50, 78)
	p := memServer(memGPU5, 32607)
	cal := &fakeCalibrator{}
	memReconciler(t, cal, mem, p).requestCalibration(context.Background(), p)
	if len(cal.started) != 1 {
		t.Errorf("started %v, want a calibration", cal.started)
	}
}

// A reset and a changed engine ask for a new measurement, so neither is answered from the past.
func TestAResetAndAnEngineChangeAreNeverAnsweredFromTheStore(t *testing.T) {
	mem := newMemoryFake()
	storedEntry(mem, memBuildA, 50, 78)
	storedEntry(mem, memBuildB, 4, 200)
	reset := memServer(memGPU5, 32607)
	reset.Annotations = map[string]string{calibrationResetAnnotation: "t1"}
	changed := memServer(memGPU5, 32607)
	changed.Status.Calibration = calibrated(memOldEngine, calTestModelA, calTestModelB)
	for name, p := range map[string]*aiv1alpha1.ModelServer{"reset": reset, memEngineKey: changed} {
		cal := &fakeCalibrator{}
		memReconciler(t, cal, mem, p).requestCalibration(context.Background(), p)
		if len(cal.started) != 1 {
			t.Errorf("%s: started %v, want a calibration", name, cal.started)
		}
	}
}

// An unreadable store is a miss: the server is measured.
func TestAnUnreadableStoreLeavesTheServerToACalibration(t *testing.T) {
	mem := newMemoryFake()
	mem.getErr = errors.New("nats down")
	p := memServer(memGPU5, 32607)
	cal := &fakeCalibrator{}
	memReconciler(t, cal, mem, p).requestCalibration(context.Background(), p)
	if len(cal.started) != 1 {
		t.Errorf("started %v, want a calibration", cal.started)
	}
}

// A fixed server needs no load time, only a speed.
func TestAFixedServerIsRestoredWithoutALoadTime(t *testing.T) {
	mem := newMemoryFake()
	storedEntry(mem, memBuildA, 0, 78)
	key := bus.CalibrationKey(memBuildA, calibrationstore.Class(memGPU5, 32607))
	e := mem.entries[key]
	e.Engine = string(aiv1alpha1.ServerTypeVLLM)
	mem.entries[key] = e
	off := false
	p := memServer(memGPU5, 32607)
	p.Spec.Type, p.Spec.Swappable, p.Spec.PinnedModel = aiv1alpha1.ServerTypeVLLM, &off, calTestModelA
	p.Spec.Servers = []aiv1alpha1.VLLMServer{{Model: calTestModelA, Endpoint: "http://" + calTestModelA}}
	p.Status.Models = p.Status.Models[:1]
	cal := &fakeCalibrator{}
	memReconciler(t, cal, mem, p).requestCalibration(context.Background(), p)
	if len(cal.started) != 0 || p.Status.Calibration == nil || p.Status.Calibration.Phase != calibrationPhaseCalibrated {
		t.Errorf("started %v, calibration %+v", cal.started, p.Status.Calibration)
	}
}

// A measurement is written once by build and class, a restored result never, and a model
// whose build is unknown, that did not fit, or whose server reports no class, not at all.
func TestMeasurementsAreKeptByBuildAndClass(t *testing.T) {
	mem := newMemoryFake()
	p := memServer(memGPU5, 32607)
	at := metav1.NewTime(time.Now())
	p.Status.Calibration = calibrated(memEngine)
	p.Status.Calibration.Models = []aiv1alpha1.ModelCalibration{
		{Model: calTestModelA, Fits: true, LoadMs: 5000, GenerateTokensPerSecond: 70, PromptTokensPerSecond: 900, CalibratedAt: &at},
		{Model: calTestModelB, Fits: true, LoadMs: 1, GenerateTokensPerSecond: 1, Reason: restoredNote, CalibratedAt: &at},
		{Model: "nobuild:1b", Fits: true, GenerateTokensPerSecond: 5, CalibratedAt: &at},
		{Model: "spill:70b", Fits: false, CalibratedAt: &at},
	}
	r := memReconciler(t, &fakeCalibrator{}, mem, p)
	r.recordCalibrations(context.Background(), p)
	r.recordCalibrations(context.Background(), p)

	if len(mem.records) != 1 {
		t.Fatalf("records = %+v, want one, once", mem.records)
	}
	got := mem.records[0]
	if got.Build != memBuildA || got.Class != "nvidia-geforce-rtx-5090-32gib" || got.LoadSeconds != 5 || got.GenerationTokensPerSecond != 70 || got.PromptTokensPerSecond != 900 {
		t.Errorf("sample = %+v", got)
	}
	// A newer measurement of the same model is a new sample.
	later := metav1.NewTime(at.Add(time.Hour))
	p.Status.Calibration.Models[0].CalibratedAt = &later
	r.recordCalibrations(context.Background(), p)
	if len(mem.records) != 2 {
		t.Errorf("a newer measurement must be recorded: %d", len(mem.records))
	}
	noClass := memServer("", 0)
	noClass.Status.Calibration = p.Status.Calibration
	memReconciler(t, &fakeCalibrator{}, mem, noClass).recordCalibrations(context.Background(), noClass)
	if len(mem.records) != 2 {
		t.Error("a server with no class keeps nothing")
	}
}

// An entry measured under another setup is another measurement: any difference in the engine,
// its version, the tensor-parallel size, the accelerator count or the maximum context calibrates.
func TestAnyDifferenceInTheSetupIsCalibrated(t *testing.T) {
	cases := map[string]func(p *aiv1alpha1.ModelServer){
		"engine version":    func(p *aiv1alpha1.ModelServer) { p.Status.ServerInfo.Version = "0.13.0" },
		"engine type":       func(p *aiv1alpha1.ModelServer) { p.Spec.Type = aiv1alpha1.ServerTypeVLLM },
		"tensor parallel":   func(p *aiv1alpha1.ModelServer) { p.Annotations = map[string]string{annotationTensorParallel: "2"} },
		"accelerator count": func(p *aiv1alpha1.ModelServer) { p.Annotations = map[string]string{annotationAcceleratorCount: "2"} },
		"maximum context":   func(p *aiv1alpha1.ModelServer) { p.Status.Models[0].ContextLength = 32768 },
	}
	for name, change := range cases {
		mem := newMemoryFake()
		storedEntry(mem, memBuildA, 50, 78)
		storedEntry(mem, memBuildB, 4, 200)
		p := memServer(memGPU5, 32607)
		change(p)
		cal := &fakeCalibrator{}
		memReconciler(t, cal, mem, p).requestCalibration(context.Background(), p)
		if len(cal.started) != 1 {
			t.Errorf("%s differs: started %v, want a calibration", name, cal.started)
		}
	}
}

// An entry with no prompt speed is not enough to predict from, so it is not restored.
func TestAnEntryWithoutAPromptSpeedIsNotRestored(t *testing.T) {
	mem := newMemoryFake()
	storedEntry(mem, memBuildA, 50, 78)
	storedEntry(mem, memBuildB, 4, 200)
	key := bus.CalibrationKey(memBuildB, calibrationstore.Class(memGPU5, 32607))
	e := mem.entries[key]
	e.PromptTokensPerSecond = 0
	mem.entries[key] = e
	p := memServer(memGPU5, 32607)
	cal := &fakeCalibrator{}
	memReconciler(t, cal, mem, p).requestCalibration(context.Background(), p)
	if len(cal.started) != 1 {
		t.Errorf("started %v, want a calibration", cal.started)
	}
}

// The same setup, as the server reports it, is restored.
func TestTheSameDeclaredSetupIsRestored(t *testing.T) {
	mem := newMemoryFake()
	for _, b := range []string{memBuildA, memBuildB} {
		storedEntry(mem, b, 50, 78)
		key := bus.CalibrationKey(b, calibrationstore.Class(memGPU5, 32607))
		e := mem.entries[key]
		e.TensorParallelSize, e.AcceleratorCount, e.MaxContext = 2, 2, 16384
		mem.entries[key] = e
	}
	p := memServer(memGPU5, 32607)
	p.Annotations = map[string]string{annotationTensorParallel: "2", annotationAcceleratorCount: "2"}
	p.Status.Models[0].ContextLength, p.Status.Models[1].ContextLength = 16384, 16384
	cal := &fakeCalibrator{}
	memReconciler(t, cal, mem, p).requestCalibration(context.Background(), p)
	if len(cal.started) != 0 {
		t.Errorf("an identical setup must be restored, started %v", cal.started)
	}
}

// A measurement carries its id and how the model was served.
func TestTheSampleCarriesItsIdAndSetup(t *testing.T) {
	mem := newMemoryFake()
	p := memServer(memGPU5, 32607)
	p.Annotations = map[string]string{annotationTensorParallel: "2"}
	p.Status.Models[0].ContextLength = 16384
	at := metav1.NewTime(time.UnixMilli(1_700_000_123_000))
	p.Status.Calibration = calibrated(memEngine)
	p.Status.Calibration.Models = []aiv1alpha1.ModelCalibration{
		{Model: calTestModelA, Fits: true, LoadMs: 5000, GenerateTokensPerSecond: 70, PromptTokensPerSecond: 900, CalibratedAt: &at}}
	memReconciler(t, &fakeCalibrator{}, mem, p).recordCalibrations(context.Background(), p)
	if len(mem.records) != 1 {
		t.Fatalf("records = %+v", mem.records)
	}
	got := mem.records[0]
	want := calibrationstore.Setup{EngineVersion: memEngine, TensorParallelSize: 2, MaxContext: 16384}
	if got.Server != calTestServer || got.Model != calTestModelA || got.MeasuredAt != 1_700_000_123_000 || got.Setup != want {
		t.Errorf("sample = %+v", got)
	}
}

// A write that failed is tried again at the next reconcile.
func TestAFailedWriteIsTriedAgain(t *testing.T) {
	p := memServer(memGPU5, 32607)
	at := metav1.NewTime(time.Now())
	p.Status.Calibration = calibrated(memEngine)
	p.Status.Calibration.Models = []aiv1alpha1.ModelCalibration{
		{Model: calTestModelA, Fits: true, LoadMs: 5000, GenerateTokensPerSecond: 70, CalibratedAt: &at}}
	fail := &failingMemory{}
	r := memReconciler(t, &fakeCalibrator{}, fail, p)
	r.recordCalibrations(context.Background(), p)
	r.recordCalibrations(context.Background(), p)
	if fail.attempts != 2 {
		t.Errorf("attempts = %d, want the write retried at the next reconcile", fail.attempts)
	}
}

type failingMemory struct{ attempts int }

func (f *failingMemory) Get(string, string) (bus.ModelCalibration, bool, error) {
	return bus.ModelCalibration{}, false, nil
}
func (f *failingMemory) Record(calibrationstore.Sample) error {
	f.attempts++
	return errors.New("conflict")
}

// The auto time scale reads speeds through the same store for a model a server has no
// measurement of itself.
func TestAutoReadsStoredSpeedsForAnUnmeasuredModel(t *testing.T) {
	mem := newMemoryFake()
	storedEntry(mem, memBuildA, 50, 39)
	p := memServer(memGPU5, 32607)
	p.Status.Ready = true
	p.Status.Models = p.Status.Models[:1]
	servers := []aiv1alpha1.ModelServer{*p}
	if got := availableGenerationSpeeds(servers, nil); len(got) != 0 {
		t.Fatalf("without the store there is no speed: %v", got)
	}
	got := availableGenerationSpeeds(servers, mem)
	if len(got) != 1 || got[0] != 39 {
		t.Errorf("stored speeds = %v, want [39]", got)
	}
	cfg := &aiv1alpha1.KubemootConfig{Spec: aiv1alpha1.KubemootConfigSpec{TimeScale: scaleAuto}}
	if d := deriveTimeScale(cfg, servers, mem); d.effective != "2" {
		t.Errorf("auto from the store = %+v, want 2", d)
	}
	// A figure measured under another setup is not read.
	p.Status.ServerInfo.Version = "0.13.0"
	if got := availableGenerationSpeeds(servers[:0:0], mem); len(got) != 0 {
		t.Fatal("no servers, no speeds")
	}
	other := *p
	if got := availableGenerationSpeeds([]aiv1alpha1.ModelServer{other}, mem); len(got) != 0 {
		t.Errorf("a stored speed measured under another setup was read: %v", got)
	}
	p.Status.ServerInfo.Version = memEngine
	// What the server measured itself wins over the store's figure.
	p.Status.Calibration = calibrated(memEngine)
	p.Status.Calibration.Models = []aiv1alpha1.ModelCalibration{{Model: calTestModelA, Fits: true, LoadMs: 1, GenerateTokensPerSecond: 78}}
	if got := availableGenerationSpeeds([]aiv1alpha1.ModelServer{*p}, mem); len(got) != 1 || got[0] != 78 {
		t.Errorf("own measurement = %v, want [78]", got)
	}
}
