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

// Package enginetest is the test support for engine adapters: a fake model
// server that speaks the OpenAI-compatible API plus the native endpoints of
// vLLM or Ollama, and the conformance table every adapter must pass.
//
// Nothing here sleeps to pace a test. A slow answer is a gate the test holds
// and releases, and a test waits for the server to have received a request
// with WaitFor, so every wait is on a state.
package enginetest

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
)

// Profile is which engine the fake server behaves like. Every profile serves
// the OpenAI-compatible API; the profile decides what else it publishes.
type Profile int

const (
	// ProfileVLLM adds /health, /is_sleeping, /sleep, /wake_up and a Prometheus
	// /metrics page: full engine state.
	ProfileVLLM Profile = iota
	// ProfileOllama adds /api/ps, /api/tags and /api/generate, and no metrics.
	ProfileOllama
	// ProfileOpaque serves only the OpenAI-compatible API: the server a generic
	// OpenAI-compatible type has to treat as fixed capacity.
	ProfileOpaque
)

// Config is the engine state the fake server publishes. Change it while the
// server runs with Fake.Update.
type Config struct {
	Profile Profile
	// Models are the served (vLLM, opaque) or downloaded (Ollama) model names.
	Models []string
	// ContextLength is max_model_len in /v1/models; 0 leaves it out.
	ContextLength int
	// Loaded is the Ollama models in memory.
	Loaded map[string]bool
	// Sleeping is the vLLM sleep state; NoSleepEndpoints makes /is_sleeping,
	// /sleep and /wake_up answer 404 like a server started without sleep mode.
	Sleeping         bool
	NoSleepEndpoints bool
	// Running, Waiting and KVCache are the vLLM metrics page; NoMetrics makes
	// /metrics answer 404 and MalformedMetrics makes it answer text that is not
	// the exposition format.
	Running, Waiting int
	KVCache          float64
	NoMetrics        bool
	MalformedMetrics bool
	// Fail answers a path with a status instead of its normal answer; FailAll
	// does so for every path that Fail does not name. 0 means no failure.
	Fail    map[string]int
	FailAll int
	// ToolCall is the function a chat request that carries tools calls.
	ToolCall string
	// Reply is the chat answer text.
	Reply string
}

// Fake is a model server for adapter tests. It records every request as
// "METHOD /path?query".
type Fake struct {
	*httptest.Server

	mu       sync.Mutex
	cfg      Config
	requests []string
	gates    map[string]chan struct{}
	changed  chan struct{}
}

// New starts a fake server with cfg and closes it when the test ends.
func New(t cleaner, cfg Config) *Fake {
	f := &Fake{cfg: cfg, gates: map[string]chan struct{}{}, changed: make(chan struct{})}
	f.Server = httptest.NewServer(f.routes())
	t.Cleanup(f.Close)
	return f
}

// cleaner is the part of testing.TB the fake needs.
type cleaner interface{ Cleanup(func()) }

// Update changes the published state; the next request sees it.
func (f *Fake) Update(change func(*Config)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change(&f.cfg)
}

// config is a copy of the current state.
func (f *Fake) config() Config {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.cfg
	c.Models = slices.Clone(c.Models)
	return c
}

// Requests is every request received so far, in order.
func (f *Fake) Requests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.requests)
}

// Hold makes requests to path wait until release is called or the client gives
// up. It is how a test makes the server slow without a timer.
func (f *Fake) Hold(path string) (release func()) {
	gate := make(chan struct{})
	f.mu.Lock()
	f.gates[path] = gate
	f.mu.Unlock()
	var once sync.Once
	return func() { once.Do(func() { close(gate) }) }
}

// WaitFor blocks until pred is true of the requests received so far, or ctx ends.
func (f *Fake) WaitFor(ctx context.Context, pred func(requests []string) bool) error {
	for {
		f.mu.Lock()
		done := pred(slices.Clone(f.requests))
		changed := f.changed
		f.mu.Unlock()
		if done {
			return nil
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// record logs the request and wakes the waiters.
func (f *Fake) record(r *http.Request) {
	entry := r.Method + " " + r.URL.RequestURI()
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, entry)
	close(f.changed)
	f.changed = make(chan struct{})
}

// gateFor is the gate held on path, nil when there is none.
func (f *Fake) gateFor(path string) chan struct{} {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.gates[path]
}

// serve wraps a handler with the recording, the held gate and the injected failure.
func (f *Fake) serve(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		f.record(r)
		if gate := f.gateFor(r.URL.Path); gate != nil {
			select {
			case <-gate:
			case <-r.Context().Done():
				return
			}
		}
		if status := f.config().failureFor(r.URL.Path); status != 0 {
			http.Error(w, "injected failure", status)
			return
		}
		h(w, r)
	}
}

// failureFor is the status injected for path, 0 when it answers normally.
func (c Config) failureFor(path string) int {
	if status, ok := c.Fail[path]; ok {
		return status
	}
	return c.FailAll
}
