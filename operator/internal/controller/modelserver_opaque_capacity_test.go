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
	"testing"

	aiv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/internal/engine/enginetest"
)

// A server whose engine publishes no state (an opaque OpenAI-compatible server)
// is placed by its declared capacity: the probe leaves the loaded models and
// memory use unknown, so the published state carries spec.scheduling.memoryMiB
// as its budget and no loaded models. See docs/architecture/model-server-adapters.md.
func TestOpaqueServerIsPlacedByDeclaredCapacity(t *testing.T) {
	fake := enginetest.New(t, enginetest.Config{Profile: enginetest.ProfileOpaque, Models: []string{enginetest.ConformanceModel}})
	spec := aiv1alpha1.ModelServerSpec{Endpoint: fake.URL, Scheduling: &aiv1alpha1.ServerScheduling{MemoryMiB: 24576}}
	snap, err := enginetest.NewOpaque(fake.Client()).Probe(context.Background(), spec)
	if err != nil {
		t.Fatal(err)
	}
	if snap.LoadedKnown {
		t.Fatal("an opaque server must leave the loaded models unknown")
	}
	capacity := &aiv1alpha1.DiscoveredCapacity{}
	applySnapshotToCapacity(capacity, snap)
	server := &aiv1alpha1.ModelServer{Spec: spec, Status: aiv1alpha1.ModelServerStatus{Capacity: capacity}}
	state := buildServerState(server)
	if state.TotalVramMiB != 24576 {
		t.Errorf("budget = %d MiB, want the declared 24576", state.TotalVramMiB)
	}
	if len(state.LoadedModels) != 0 {
		t.Errorf("loaded models = %v, want none: the engine does not say", state.LoadedModels)
	}
}
