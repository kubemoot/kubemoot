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

// Package vllm is the engine adapter for vLLM servers that someone else runs.
// vLLM's sleep mode serves one model per server, so a server is a set of
// servers: one OpenAI-compatible endpoint per served model, all but one of them
// asleep on a shared accelerator. The adapter reads each server's /health,
// /v1/models, /is_sleeping and /metrics, makes a model ready by waking its
// server (after putting any other awake vLLM server of the ModelServer to sleep), and
// releases a model by putting its server to sleep. It never restarts a server:
// a restart takes 34 to 47 s where a wake takes 0.7 to 4.9 s.
package vllm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	aiv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/internal/engine"
)

// sleepStateReadFmt wraps a failure to read whether the server sleeps, with the model name.
const sleepStateReadFmt = "reading the sleep state of %q: %w"

const (
	pathHealth      = "/health"
	pathModels      = "/v1/models"
	pathIsSleeping  = "/is_sleeping"
	pathMetrics     = "/metrics"
	pathSleep       = "/sleep"
	pathWakeUp      = "/wake_up"
	pathCollective  = "/collective_rpc"
	contentTypeJSON = "application/json"

	// maxBody caps what is read from any answer; a /metrics page is the largest.
	maxBody = 8 << 20
)

// DefaultMaxSequences is vLLM's default ceiling on the sequences one server schedules
// at once. A server batches requests and has no fixed slots; this is the parallelism
// the operator publishes for a vLLM server, so a reader that divides by it does not
// serialize the batch.
const DefaultMaxSequences = 256

// Adapter talks to the vLLM servers of one ModelServer over HTTP.
type Adapter struct {
	client *http.Client
	// drainPoll and drainLimit pace and bound the wait for a server to go idle before
	// it is put to sleep; zero means the defaults.
	drainPoll, drainLimit time.Duration
}

var _ engine.Adapter = (*Adapter)(nil)

// New returns an Adapter that calls vLLM with client.
func New(client *http.Client) *Adapter {
	return &Adapter{client: client}
}

// Factory is the engine.Factory for vLLM.
func Factory(client *http.Client) engine.Adapter {
	return New(client)
}

// statusError is an answer with a status other than the one expected.
type statusError struct {
	path string
	code int
}

func (e *statusError) Error() string {
	return fmt.Sprintf("vLLM %s returned status %d", e.path, e.code)
}

// isNotFound reports whether err is a 404, which is how a server started
// without sleep mode answers the sleep endpoints.
func isNotFound(err error) bool {
	var se *statusError
	return errors.As(err, &se) && se.code == http.StatusNotFound
}

// serversOf is the servers the spec lists; none when the spec has no vllm block.
func serversOf(spec aiv1alpha1.ModelServerSpec) []aiv1alpha1.VLLMServer {
	return spec.Servers
}

// serverFor is the server that serves model.
func serverFor(spec aiv1alpha1.ModelServerSpec, model string) (aiv1alpha1.VLLMServer, error) {
	for _, s := range serversOf(spec) {
		if s.Model == model {
			return s, nil
		}
	}
	return aiv1alpha1.VLLMServer{}, fmt.Errorf("no vLLM server serves model %q", model)
}

// Ready wakes the vLLM server of model. Any other vLLM server of the ModelServer that is
// awake is put to sleep first, once it holds no request, so the accelerator has
// room; a server that does not answer holds nothing and is left alone. A model whose server is already
// awake, or has no sleep endpoints, needs nothing.
func (a *Adapter) Ready(ctx context.Context, spec aiv1alpha1.ModelServerSpec, model string) error {
	target, err := serverFor(spec, model)
	if err != nil {
		return err
	}
	level := spec.SleepLevelOrDefault()
	// Waking the model first puts the other awake models to sleep, also for a fixed model:
	// the first wake of a server that became fixed is a transition, and the accelerator
	// may not hold both. Once the fixed model is awake nothing puts it or the rest to sleep.
	for _, other := range byEndpoint(serversOf(spec)) {
		if other.endpoint == target.Endpoint {
			continue // the target's own server, whatever alias it is asked for by
		}
		if err := a.sleepIfAwake(ctx, other, level); err != nil {
			return err
		}
	}
	sleeping, err := a.isSleeping(ctx, target.Endpoint)
	if isNotFound(err) {
		return nil // no sleep endpoints: the server is always awake
	}
	if err != nil {
		return fmt.Errorf(sleepStateReadFmt, model, err)
	}
	if !sleeping {
		return nil
	}
	return a.wake(ctx, target.Endpoint, level)
}

// Release puts the server of model to sleep at the server's sleep level. A
// server already asleep is left as it is.
func (a *Adapter) Release(ctx context.Context, spec aiv1alpha1.ModelServerSpec, model string) error {
	if !spec.IsSwappable() {
		return nil // a fixed model is never put to sleep
	}
	target, err := serverFor(spec, model)
	if err != nil {
		return err
	}
	sleeping, err := a.isSleeping(ctx, target.Endpoint)
	if err != nil {
		return fmt.Errorf(sleepStateReadFmt, model, err)
	}
	if sleeping {
		return nil
	}
	return a.sleepWhenIdle(ctx, namesAt(spec, target.Endpoint), target.Endpoint, spec.SleepLevelOrDefault())
}

// sleepIfAwake puts srv to sleep when it is awake. A server that is down (its
// /health does not answer either) holds no accelerator memory and is skipped. A
// server that answers but has no sleep endpoints cannot give up the accelerator,
// and one whose sleep state cannot be read might still hold it; both are errors.
func (a *Adapter) sleepIfAwake(ctx context.Context, srv endpointModels, level int) error {
	sleeping, err := a.isSleeping(ctx, srv.endpoint)
	switch {
	case isNotFound(err):
		return fmt.Errorf("the vLLM server for %q is awake but has no sleep mode: start it with --enable-sleep-mode and VLLM_SERVER_DEV_MODE=1", srv.models[0])
	case err != nil:
		if _, healthErr := a.get(ctx, srv.endpoint, pathHealth); healthErr != nil {
			return nil
		}
		return fmt.Errorf(sleepStateReadFmt, srv.models[0], err)
	case sleeping:
		return nil
	}
	return a.sleepWhenIdle(ctx, srv.models, srv.endpoint, level)
}

// sleep asks the server to sleep at level.
func (a *Adapter) sleep(ctx context.Context, endpoint string, level int) error {
	return a.post(ctx, endpoint, fmt.Sprintf("%s?level=%d", pathSleep, level), nil)
}

// wake brings a sleeping server back. After a level 2 sleep the weights are gone:
// restore the weight buffers, reload the weights from disk, then restore the
// key-value cache, in that order. After a level 1 sleep one call restores
// everything. This is the one place that wakes a server: the kubemoot-vllm chart's
// launcher leaves every server asleep, and agents ask the operator to wake one over
// NATS (ModelLifecycleServer).
func (a *Adapter) wake(ctx context.Context, endpoint string, level int) error {
	if level == 2 {
		return a.wakeAfterLevelTwo(ctx, endpoint)
	}
	return a.post(ctx, endpoint, pathWakeUp, nil)
}

// wakeAfterLevelTwo is the three requests that restore a server that dropped its weights.
func (a *Adapter) wakeAfterLevelTwo(ctx context.Context, endpoint string) error {
	steps := []struct {
		path string
		body []byte
	}{
		{pathWakeUp + "?tags=weights", nil},
		{pathCollective, []byte(`{"method":"reload_weights"}`)},
		{pathWakeUp + "?tags=kv_cache", nil},
	}
	for _, s := range steps {
		if err := a.post(ctx, endpoint, s.path, s.body); err != nil {
			return err
		}
	}
	return nil
}

// isSleeping reads /is_sleeping. A server without sleep mode answers 404; the
// caller decides what that means.
func (a *Adapter) isSleeping(ctx context.Context, endpoint string) (bool, error) {
	body, err := a.get(ctx, endpoint, pathIsSleeping)
	if err != nil {
		return false, err
	}
	var out struct {
		IsSleeping bool `json:"is_sleeping"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return false, fmt.Errorf("decode vLLM %s: %w", pathIsSleeping, err)
	}
	return out.IsSleeping, nil
}

// get GETs endpoint+path and returns a 200 answer's body.
func (a *Adapter) get(ctx context.Context, endpoint, path string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, join(endpoint, path), nil)
	if err != nil {
		return nil, err
	}
	resp, err := a.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, &statusError{path: path, code: resp.StatusCode}
	}
	return body, nil
}

// post POSTs body (JSON when present) to endpoint+path and wants a 2xx answer.
func (a *Adapter) post(ctx context.Context, endpoint, path string, body []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, join(endpoint, path), bytes.NewReader(body))
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", contentTypeJSON)
	}
	resp, err := a.client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxBody))
	if resp.StatusCode/100 != 2 {
		return &statusError{path: path, code: resp.StatusCode}
	}
	return nil
}

// join appends path (which may carry a query) to a server's base URL.
func join(endpoint, path string) string {
	return strings.TrimRight(endpoint, "/") + path
}

// ServedModel is one model a vLLM server lists on /v1/models.
type ServedModel struct {
	// ID is the served name (--served-model-name).
	ID string
	// Root is where the server loaded the weights from: the Hugging Face
	// repository, or a path. Empty when the server does not say.
	Root string
	// MaxModelLen is the context window in tokens the server runs the model with
	// (max_model_len); 0 when the server does not say.
	MaxModelLen int
}

// ServedModels asks the server at endpoint which models it serves.
func (a *Adapter) ServedModels(ctx context.Context, endpoint string) ([]ServedModel, error) {
	body, err := a.get(ctx, endpoint, pathModels)
	if err != nil {
		return nil, err
	}
	var out struct {
		Data []struct {
			ID          string `json:"id"`
			Root        string `json:"root"`
			MaxModelLen int    `json:"max_model_len"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("decode vLLM %s: %w", pathModels, err)
	}
	models := make([]ServedModel, 0, len(out.Data))
	for _, m := range out.Data {
		models = append(models, ServedModel{ID: m.ID, Root: m.Root, MaxModelLen: m.MaxModelLen})
	}
	return models, nil
}

// ServedContexts is the context window of each served name in served, by name,
// limited to the names in wanted (all of them when wanted is nil). A name the server
// listed without a usable max_model_len is present with 0: the server was asked
// and does not say. A name the server did not list is absent.
func ServedContexts(served []ServedModel, wanted []string) map[string]int {
	out := make(map[string]int, len(served))
	for _, m := range served {
		if wanted != nil && !slices.Contains(wanted, m.ID) {
			continue
		}
		out[m.ID] = max(m.MaxModelLen, 0)
	}
	return out
}
