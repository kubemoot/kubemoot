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

// kubemootconfig_timescale.go derives and publishes the cluster's time scale. A scale of
// "auto" is the reference generation speed over the median measured generation speed of the
// models the catalog serves (fitnessscript.AutoTimeScale). The operator derives it here, once,
// and publishes it on KubemootConfig status, so the fitness controllers and the shell test
// scripts all read the same value instead of deriving it again.
package controller

import (
	"context"
	"reflect"
	"slices"

	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/pkg/calibrationstore"
	"github.com/kubemoot/kubemoot/operator/pkg/fitnessscript"
)

// availableGenerationSpeeds are the calibrated generation speeds, in tokens per second, of
// the models the ready servers offer for placement: each model counts once, at the speed of
// the fastest server that has it, since a call goes where it finishes soonest. A fixed server
// offers only its fixed model. A model calibration did not measure has no speed.
func availableGenerationSpeeds(servers []kubemootv1alpha1.ModelServer, memory calibrationMemory) []int64 {
	best := map[string]int64{}
	for i := range servers {
		p := &servers[i]
		if !p.Status.Ready {
			continue
		}
		measured := ownSpeeds(p)
		for model, speed := range measured {
			best[model] = max(best[model], speed)
		}
		for model, speed := range storedSpeeds(p, memory, measured) {
			best[model] = max(best[model], speed)
		}
	}
	speeds := make([]int64, 0, len(best))
	for _, s := range best {
		speeds = append(speeds, s)
	}
	slices.Sort(speeds)
	return speeds
}

// ownSpeeds are the generation speeds the server's own calibration measured, by model.
func ownSpeeds(p *kubemootv1alpha1.ModelServer) map[string]int64 {
	out := map[string]int64{}
	if p.Status.Calibration == nil {
		return out
	}
	for _, m := range p.Status.Calibration.Models {
		if m.Fits && m.HasSpeeds() && m.GenerateTokensPerSecond > 0 && p.OffersModel(m.Model) {
			out[m.Model] = m.GenerateTokensPerSecond
		}
	}
	return out
}

// storedSpeeds are the generation speeds the calibration store holds for the models the
// server offers and has no measurement of itself, by its build and accelerator class, the
// same source a returning server is restored from. A server that reports no class, a model
// without a build, or a store that cannot be read gives none.
func storedSpeeds(p *kubemootv1alpha1.ModelServer, memory calibrationMemory, measured map[string]int64) map[string]int64 {
	class := serverClass(p)
	if memory == nil || class == "" {
		return nil
	}
	out := map[string]int64{}
	for _, m := range p.Status.Models {
		if _, own := measured[m.Name]; own || m.Build == nil || !p.OffersModel(m.Name) {
			continue
		}
		if speed := storedSpeed(p, memory, m.Name, m.Build.ID, class); speed > 0 {
			out[m.Name] = speed
		}
	}
	return out
}

// storedSpeed is the generation speed the store holds for the build on the class when it was
// measured under the setup the server serves the model with; 0 otherwise.
func storedSpeed(p *kubemootv1alpha1.ModelServer, memory calibrationMemory, model, build, class string) int64 {
	e, ok, err := memory.Get(build, class)
	if err != nil || !ok || calibrationstore.SetupOf(e) != setupOf(p, model) {
		return 0
	}
	return e.GenerationTokensPerSecond
}

// timeScaleReference is the configured reference speed, or the default.
func timeScaleReference(config *kubemootv1alpha1.KubemootConfig) int64 {
	if config.Spec.TimeScaleReference > 0 {
		return int64(config.Spec.TimeScaleReference)
	}
	return fitnessscript.DefaultTimeScaleReference
}

// timeScaleStatus is what the operator publishes about the time scale.
type timeScaleStatus struct {
	effective, auto, note string
}

// deriveTimeScale resolves the cluster's scale from its spec and the measured speeds:
// auto is always derived; the effective scale is that value when spec.timeScale asks for
// it, else the spec's own canonical scale (an unreadable one is 1, the schema refuses it).
func deriveTimeScale(config *kubemootv1alpha1.KubemootConfig, servers []kubemootv1alpha1.ModelServer, memory calibrationMemory) timeScaleStatus {
	auto, note := fitnessscript.AutoTimeScale(timeScaleReference(config), availableGenerationSpeeds(servers, memory))
	out := timeScaleStatus{auto: auto, effective: auto, note: note}
	if fitnessscript.IsAutoTimeScale(config.Spec.TimeScale) {
		return out
	}
	canonical, err := fitnessscript.CanonicalTimeScale(config.Spec.TimeScale)
	if err != nil {
		canonical = fitnessscript.DefaultTimeScale
	}
	out.effective, out.note = canonical, ""
	return out
}

// publishTimeScale sets the derived scale on the status and reports whether it changed.
func publishTimeScale(config *kubemootv1alpha1.KubemootConfig, servers []kubemootv1alpha1.ModelServer, memory calibrationMemory) bool {
	d := deriveTimeScale(config, servers, memory)
	st := &config.Status
	changed := st.EffectiveTimeScale != d.effective || st.AutoTimeScale != d.auto || st.TimeScaleNote != d.note
	st.EffectiveTimeScale, st.AutoTimeScale, st.TimeScaleNote = d.effective, d.auto, d.note
	return changed
}

// listServers reads every ModelServer; a failure leaves the speeds unknown, which derives 1.
func (r *KubemootConfigReconciler) listServers(ctx context.Context) []kubemootv1alpha1.ModelServer {
	var list kubemootv1alpha1.ModelServerList
	if err := r.List(ctx, &list); err != nil {
		return nil
	}
	return list.Items
}

// GetAutoTimeScale is the scale "auto" resolves to, as the operator published it; "1" before
// it has published one.
func (c *ConfigCache) GetAutoTimeScale() string {
	if c == nil {
		return fitnessscript.DefaultTimeScale
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.config == nil || c.config.Status.AutoTimeScale == "" {
		return fitnessscript.DefaultTimeScale
	}
	return c.config.Status.AutoTimeScale
}

// ResolveAutoTimeScale is raw, with "auto" replaced by the published derived scale.
func (c *ConfigCache) ResolveAutoTimeScale(raw string) string {
	if fitnessscript.IsAutoTimeScale(raw) {
		return c.GetAutoTimeScale()
	}
	return raw
}

// calibratedSpeedsChanged is true for a ModelServer update that changes what the time scale
// rests on: its readiness, its fixed-model setting, or a generation speed calibration recorded.
var calibratedSpeedsChanged = predicate.Funcs{
	CreateFunc: func(event.CreateEvent) bool { return true },
	DeleteFunc: func(event.DeleteEvent) bool { return true },
	UpdateFunc: func(e event.UpdateEvent) bool {
		oldP, okOld := e.ObjectOld.(*kubemootv1alpha1.ModelServer)
		newP, okNew := e.ObjectNew.(*kubemootv1alpha1.ModelServer)
		if !okOld || !okNew {
			return false
		}
		return !reflect.DeepEqual(availableGenerationSpeeds([]kubemootv1alpha1.ModelServer{*oldP}, nil),
			availableGenerationSpeeds([]kubemootv1alpha1.ModelServer{*newP}, nil))
	},
	GenericFunc: func(event.GenericEvent) bool { return false },
}

// defaultConfigRequest maps any ModelServer event to the default KubemootConfig.
func defaultConfigRequest(context.Context, client.Object) []reconcile.Request {
	return []reconcile.Request{{NamespacedName: client.ObjectKey{Name: DefaultKubemootConfigName}}}
}

// watchServerSpeeds re-derives the time scale when a server's measured speeds change.
func watchServerSpeeds() (client.Object, handler.EventHandler) {
	return &kubemootv1alpha1.ModelServer{}, handler.EnqueueRequestsFromMapFunc(defaultConfigRequest)
}
