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

// Package engine is the seam between the operator and a model server's engine
// (Ollama and vLLM). An Adapter probes one server and reports what the published
// server-state contract carries, and asks the engine to make a model ready or
// release it. The package holds the interface, the snapshot a probe returns, and
// the registry that picks an adapter by ModelServer spec.type; each engine's
// adapter lives in its own package below and is registered by the caller.
//
// An adapter is given the server's whole spec, because a server may be one server,
// a pool behind one address, or one server per model; nothing here assumes one process.
package engine

import (
	"context"
	"time"

	aiv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// ModelState is where one model stands on a server.
type ModelState string

const (
	// StateAwake is a model loaded and ready to answer now.
	StateAwake ModelState = "awake"
	// StateAsleep is a model the engine parked and can wake quickly.
	StateAsleep ModelState = "asleep"
	// StateAvailable is a model the server has but has not loaded.
	StateAvailable ModelState = "available"
	// StateDraining is an awake model about to be put to sleep: it finishes the calls
	// it holds and takes no new one. An adapter does not probe it; the operator
	// publishes it while a switch waits (see DrainNotifier).
	StateDraining ModelState = "draining"
)

// Snapshot is what one probe of a server found. A field the engine does not
// report, or could not read this time, is nil or false; that means "unknown",
// never "none".
type Snapshot struct {
	// Loaded is the models loaded now, with their memory use. It is meaningful
	// only when LoadedKnown is true; an empty list then means nothing is loaded.
	Loaded      []aiv1alpha1.LoadedModel
	LoadedKnown bool
	// LoadedSizesKnown is true when Loaded carries each model's accelerator memory,
	// so the accelerator memory in use can be read from it.
	LoadedSizesKnown bool
	// Available is the models the server has downloaded, loaded or not. It is
	// meaningful only when AvailableKnown is true.
	Available      []aiv1alpha1.AvailableModel
	AvailableKnown bool

	// ModelStates is the state of each model by name; nil when the engine could
	// not tell which models are loaded.
	ModelStates map[string]ModelState
	// RequestsRunning and RequestsWaiting are the engine's own request counts. For a
	// ModelServer of several vLLM servers they are summed over the vLLM servers that answered.
	RequestsRunning *int
	RequestsWaiting *int
	// KVCacheUsage is the fraction of the engine's key-value cache in use, 0 to 1. For a
	// ModelServer of several vLLM servers it is the highest of the vLLM servers that answered: the
	// cache closest to full.
	KVCacheUsage *float64
	// MetricsRead is true when the engine's own metrics were read from at least one
	// server, even if the page carried none of the figures here; false means the
	// engine exports none or every read failed.
	MetricsRead bool
	// GenerationTokens is each server's running count of generated tokens, by the
	// server's endpoint. A count only ever grows (until that server restarts), so two
	// readings of one endpoint give its rate; keeping them apart means one server
	// that restarts or does not answer cannot distort the rate of the others. Nil when
	// the engine exports none.
	GenerationTokens map[string]float64
	// MetricsReadAt is when the operator read the metrics above; the zero time when
	// MetricsRead is false. GenerationTokensPerSecond is the rate between this reading
	// and the one before it, nil when no server has two comparable readings. The
	// operator fills both from consecutive probes; an adapter leaves them unset.
	MetricsReadAt             time.Time
	GenerationTokensPerSecond *float64
	// ContextLengths is the context window in tokens each served model gets per
	// request, by model name. A model present with 0 was asked about and the engine
	// gave no window; a model absent could not be asked (its server did not answer).
	ContextLengths map[string]int
	// AcceleratorModel is the accelerator's name as the engine itself reports it,
	// such as "NVIDIA GeForce RTX 5090"; empty when the engine does not say.
	AcceleratorModel string
	// SwitchCostMs is the observed time to make each model ready, by model.
	SwitchCostMs map[string]int64
	// HostMemoryParkedMiB is the host memory holding the weights of sleeping models.
	HostMemoryParkedMiB *int64
}

// AcceleratorMemoryUsedMiB is the accelerator memory in MiB the loaded models hold. Memory a
// model holds in host RAM is not counted.
func (s Snapshot) AcceleratorMemoryUsedMiB() int64 {
	var total int64
	for _, m := range s.Loaded {
		total += m.AcceleratorBytes()
	}
	return total / (1024 * 1024)
}

// Adapter is how the operator talks to one engine. Implementations are safe for
// concurrent use.
type Adapter interface {
	// Probe asks the server described by spec what it holds and how busy it is. It
	// returns an error only when the server gave no usable answer at all; a
	// partial answer returns a Snapshot with the unread fields unknown.
	Probe(ctx context.Context, spec aiv1alpha1.ModelServerSpec) (Snapshot, error)
	// Ready asks the server to make model ready to answer. Load on demand stays
	// the rule: callers ask when a call needs the model, never ahead of time.
	Ready(ctx context.Context, spec aiv1alpha1.ModelServerSpec, model string) error
	// Release asks the server to free what model holds.
	Release(ctx context.Context, spec aiv1alpha1.ModelServerSpec, model string) error
}
