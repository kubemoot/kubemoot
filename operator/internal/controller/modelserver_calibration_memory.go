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

// modelserver_calibration_memory.go keeps what calibration measured by model build and
// accelerator class (the kubemoot_model_calibration bucket), so figures outlive a server:
// the operator writes a model's entry when a calibration measured it, and reads the
// entries before calibrating, so a returning accelerator of the same class serving the
// same builds is not calibrated again. The ModelServer status keeps showing its own values,
// which the restored ones fill in.
package controller

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	aiv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/pkg/bus"
	"github.com/kubemoot/kubemoot/operator/pkg/calibrationstore"
)

// restoredNote marks a calibration result that was restored from an earlier measurement of
// the same build on the same accelerator class, not measured on this server.
const restoredNote = "restored from an earlier measurement of this build on this accelerator class"

// calibrationMemory is what the controllers use of the calibration store.
type calibrationMemory interface {
	Get(build, class string) (bus.ModelCalibration, bool, error)
	Record(calibrationstore.Sample) error
}

// serverClass is the accelerator class the server reports; "" when it reports none.
func serverClass(p *aiv1alpha1.ModelServer) string {
	return calibrationstore.Class(p.Status.Capacity.Accelerator(), p.Status.Capacity.TotalMiB())
}

// catalogBuildOf is the build id the server's catalog gives the model; "" when it names none.
func catalogBuildOf(p *aiv1alpha1.ModelServer, model string) string {
	for _, m := range p.Status.Models {
		if m.Name == model && m.Build != nil {
			return m.Build.ID
		}
	}
	return ""
}

const (
	// annotationTensorParallel and annotationAcceleratorCount say how the model is spread over
	// accelerators when the status cannot: a stored calibration is restored only for the same.
	annotationTensorParallel   = "kubemoot.ai/tensor-parallel-size"
	annotationAcceleratorCount = "kubemoot.ai/accelerator-count"
)

// setupOf is how the server serves the model: its engine and version, the tensor-parallel size
// and accelerator count the server declares (zero when it does not), and the context the catalog
// (else the server) reports. A stored calibration is restored only for an identical setup.
func setupOf(p *aiv1alpha1.ModelServer, model string) calibrationstore.Setup {
	return calibrationstore.Setup{
		Engine: string(p.Spec.Type), EngineVersion: engineVersion(p),
		TensorParallelSize: annotationInt(p, annotationTensorParallel),
		AcceleratorCount:   annotationInt(p, annotationAcceleratorCount),
		MaxContext:         maxContextOf(p, model),
	}
}

// annotationInt is a whole-number annotation of the server; 0 when absent or not a number.
func annotationInt(p *aiv1alpha1.ModelServer, key string) int64 {
	n, err := strconv.ParseInt(strings.TrimSpace(p.Annotations[key]), 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// maxContextOf is the context window, in tokens, the catalog gives the model, else the one the
// server reports; 0 when neither does.
func maxContextOf(p *aiv1alpha1.ModelServer, model string) int64 {
	for _, m := range p.Status.Models {
		if m.Name == model && m.ContextLength > 0 {
			return int64(m.ContextLength)
		}
	}
	if p.Status.Capacity != nil {
		return int64(p.Status.Capacity.ContextLength)
	}
	return 0
}

// calibrationRecords remembers what was last written for each server and model, so a
// reconcile that sees the same calibration again does not count it twice.
type calibrationRecords struct {
	mu   sync.Mutex
	seen map[string]time.Time
}

// firstSight reports whether this server's measurement of the model, made at "at", has not
// been seen, and marks it seen.
func (c *calibrationRecords) firstSight(server, model string, at time.Time) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.seen == nil {
		c.seen = map[string]time.Time{}
	}
	key := server + "/" + model
	if prev, ok := c.seen[key]; ok && !at.After(prev) {
		return false
	}
	c.seen[key] = at
	return true
}

// recordCalibrations writes to the store each model this server's calibration measured
// since the last look. A result restored from the store is not a measurement and is never
// written back. A failed write is logged and tried again at the next reconcile.
func (r *ModelServerReconciler) recordCalibrations(ctx context.Context, p *aiv1alpha1.ModelServer) {
	class := serverClass(p)
	if r.CalibrationMemory == nil || class == "" || p.Status.Calibration == nil {
		return
	}
	for _, m := range p.Status.Calibration.Models {
		build := catalogBuildOf(p, m.Model)
		if build == "" || !measuredHere(m) || !r.records.firstSight(p.Name, m.Model, m.CalibratedAt.Time) {
			continue
		}
		sample := calibrationstore.Sample{Build: build, Class: class, Setup: setupOf(p, m.Model),
			Server: p.Name, Model: m.Model, MeasuredAt: m.CalibratedAt.UnixMilli(), LoadSeconds: float64(m.LoadMs) / 1000,
			GenerationTokensPerSecond: m.GenerateTokensPerSecond, PromptTokensPerSecond: m.PromptTokensPerSecond}
		if err := r.CalibrationMemory.Record(sample); err != nil {
			logf.FromContext(ctx).WithName("calibration").Info("could not keep a calibration by build", "server", p.Name, "model", m.Model, "err", err)
			r.records.forget(p.Name, m.Model)
		}
	}
}

// measuredHere is a result this server's calibration measured: it fits, has speeds and a time,
// and was not restored from the store.
func measuredHere(m aiv1alpha1.ModelCalibration) bool {
	return m.Fits && m.HasSpeeds() && m.CalibratedAt != nil && m.Reason != restoredNote
}

// forget lets the next look at a measurement write it again.
func (c *calibrationRecords) forget(server, model string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.seen, server+"/"+model)
}

// restorable says whether the need can be answered from the store: a server never calibrated,
// or with bound models not measured or measured without a speed or load time. A reset or a
// changed engine asks for a new measurement, so neither is answered from the past.
func restorable(need calibrationNeed) bool {
	return need.Key == needKeyNew || strings.HasPrefix(need.Key, "models/") || strings.HasPrefix(need.Key, "costs/")
}

// restoreCalibration answers the need from the store when every model it covers has an
// entry for its build on this server's accelerator class: the entries become the server's
// calibration results, the run is Calibrated, and nothing is measured. It reports whether it
// did. A model without an entry, a server that reports no class, or a store that cannot be
// read leaves the need to a calibration, which measures the models itself.
func (r *ModelServerReconciler) restoreCalibration(ctx context.Context, p *aiv1alpha1.ModelServer, need calibrationNeed, bound []string) bool {
	class := serverClass(p)
	if r.CalibrationMemory == nil || class == "" || !restorable(need) || len(bound) == 0 {
		return false
	}
	covered := modelsToCover(p, need, bound)
	if len(covered) == 0 {
		return false
	}
	results, ok := r.storedResults(ctx, p, covered, class)
	if !ok {
		return false
	}
	now := metav1.Now()
	logf.FromContext(ctx).WithName("calibration").Info("restored a calibration from earlier measurements", "server", p.Name, "class", class, "models", covered)
	return r.patchStatus(ctx, p, func(s *aiv1alpha1.ModelServerStatus) {
		s.Calibration = mergeRestored(s.Calibration, results, engineVersion(p), now)
		s.CalibrationRequest = &aiv1alpha1.CalibrationRequest{Key: need.Key, RequestedAt: now,
			Reason: fmt.Sprintf("%s (%d models)", restoredNote, len(results))}
	})
}

// storedResults are the results the store holds for every model, restored; ok is false when
// any model lacks an entry with what placement needs, or the store cannot be read.
func (r *ModelServerReconciler) storedResults(ctx context.Context, p *aiv1alpha1.ModelServer, models []string,
	class string) ([]aiv1alpha1.ModelCalibration, bool) {
	results := make([]aiv1alpha1.ModelCalibration, 0, len(models))
	for _, model := range models {
		entry, ok, err := r.CalibrationMemory.Get(catalogBuildOf(p, model), class)
		if err != nil {
			logf.FromContext(ctx).WithName("calibration").Info("could not read a calibration by build", "server", p.Name, "model", model, "err", err)
			return nil, false
		}
		if !ok || !usable(p, model, entry) {
			return nil, false
		}
		results = append(results, restoredResult(model, entry))
	}
	return results, true
}

// usable is whether an entry holds what placement predicts from (a generation and a prompt
// speed, and a load time on a server whose models are switched) and was measured under the
// setup this server serves the model with. Any difference in the setup is a different
// measurement.
func usable(p *aiv1alpha1.ModelServer, model string, e bus.ModelCalibration) bool {
	if e.GenerationTokensPerSecond <= 0 || e.PromptTokensPerSecond <= 0 || (p.Spec.IsSwappable() && e.LoadSeconds <= 0) {
		return false
	}
	return calibrationstore.SetupOf(e) == setupOf(p, model)
}

// modelsToCover are the models the need asks to have an answer for: the ones it names, or
// every bound model for a server never calibrated.
func modelsToCover(p *aiv1alpha1.ModelServer, need calibrationNeed, bound []string) []string {
	switch {
	case need.Key == needKeyNew:
		return bound
	case strings.HasPrefix(need.Key, "costs/"):
		return unmeasuredCosts(p, bound)
	}
	if p.Status.Calibration == nil {
		return bound
	}
	return uncalibrated(p.Status.Calibration, bound)
}

// restoredResult is a measured result built from a stored entry.
func restoredResult(model string, e bus.ModelCalibration) aiv1alpha1.ModelCalibration {
	at := metav1.NewTime(time.UnixMilli(e.LastUpdated))
	return aiv1alpha1.ModelCalibration{Model: model, Fits: true, Status: aiv1alpha1.ModelCalibrationMeasured,
		LoadMs: int64(math.Round(e.LoadSeconds * 1000)), GenerateTokensPerSecond: e.GenerationTokensPerSecond,
		PromptTokensPerSecond: e.PromptTokensPerSecond, Reason: restoredNote, CalibratedAt: &at}
}

// mergeRestored is the calibration with the restored results in place of any earlier
// result for the same model, Calibrated now.
func mergeRestored(cal *aiv1alpha1.ServerCalibration, results []aiv1alpha1.ModelCalibration, engine string, now metav1.Time) *aiv1alpha1.ServerCalibration {
	out := &aiv1alpha1.ServerCalibration{}
	if cal != nil {
		out = cal.DeepCopy()
	}
	restored := map[string]bool{}
	for _, res := range results {
		restored[res.Model] = true
	}
	kept := out.Models[:0]
	for _, m := range out.Models {
		if !restored[m.Model] {
			kept = append(kept, m)
		}
	}
	out.Models = append(kept, results...)
	out.Phase, out.Message = "Calibrated", restoredNote
	out.Reason = ""
	out.CompletedAt, out.UpdatedAt = &now, &now
	if out.EngineVersion == "" {
		out.EngineVersion = engine
	}
	return out
}
