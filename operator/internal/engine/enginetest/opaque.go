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

package enginetest

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	aiv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/internal/engine"
)

// OpaqueAdapter is the reference adapter for an OpenAI-compatible server that
// publishes no engine state: llama.cpp's llama-server, LM Studio, LocalAI and
// the like. It is the shape a generic OpenAI-compatible server type takes, and
// it is not registered for any ModelServer type. Its rule is fixed capacity:
//
//   - Probe reads /v1/models and nothing else. Every listed model is awake, the
//     server holds what it lists, and nothing about memory, queues or cache is
//     reported, so the fields stay unknown. Capacity comes from the
//     ModelServer's declared scheduling memory, not from the engine.
//   - Ready and Release do nothing: the server cannot load or unload a model on
//     request, so no call is sent.
type OpaqueAdapter struct {
	client *http.Client
}

var _ engine.Adapter = (*OpaqueAdapter)(nil)

// NewOpaque returns an OpaqueAdapter that calls the server with client.
func NewOpaque(client *http.Client) engine.Adapter {
	return &OpaqueAdapter{client: client}
}

// Probe lists the server's models. It fails when /v1/models does not answer
// with a model list.
func (a *OpaqueAdapter) Probe(ctx context.Context, spec aiv1alpha1.ModelServerSpec) (engine.Snapshot, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(spec.Endpoint, "/")+pathModels, nil)
	if err != nil {
		return engine.Snapshot{}, err
	}
	resp, err := a.client.Do(req)
	if err != nil {
		return engine.Snapshot{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return engine.Snapshot{}, fmt.Errorf("%s returned status %d", pathModels, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return engine.Snapshot{}, err
	}
	return opaqueSnapshot(body)
}

// opaqueSnapshot is what /v1/models says and no more.
func opaqueSnapshot(body []byte) (engine.Snapshot, error) {
	var list struct {
		Data []struct {
			ID          string `json:"id"`
			MaxModelLen int    `json:"max_model_len"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		return engine.Snapshot{}, fmt.Errorf("decode %s: %w", pathModels, err)
	}
	snap := engine.Snapshot{
		AvailableKnown: true,
		ModelStates:    map[string]engine.ModelState{},
		ContextLengths: map[string]int{},
	}
	for _, m := range list.Data {
		snap.Available = append(snap.Available, aiv1alpha1.AvailableModel{Name: m.ID})
		snap.ModelStates[m.ID] = engine.StateAwake
		snap.ContextLengths[m.ID] = max(m.MaxModelLen, 0)
	}
	return snap, nil
}

// Ready does nothing: a fixed-capacity server has every model it lists ready.
func (*OpaqueAdapter) Ready(context.Context, aiv1alpha1.ModelServerSpec, string) error { return nil }

// Release does nothing: the server cannot give a model up.
func (*OpaqueAdapter) Release(context.Context, aiv1alpha1.ModelServerSpec, string) error { return nil }
