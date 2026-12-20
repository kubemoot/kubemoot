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
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
)

// The paths the fake serves.
const (
	pathModels  = "/v1/models"
	pathChat    = "/v1/chat/completions"
	pathHealth  = "/health"
	pathSleep   = "/is_sleeping"
	pathDoSleep = "/sleep"
	pathWake    = "/wake_up"
	pathMetrics = "/metrics"
	pathPS      = "/api/ps"
	pathTags    = "/api/tags"
	pathGen     = "/api/generate"

	contentType = "Content-Type"
	jsonType    = "application/json"

	keyModel     = "model"
	keyContent   = "content"
	keyToolCalls = "tool_calls"
	keyObject    = "object"
)

// routes is the handler for the fake's profile. The profile is fixed when the
// server starts; the state behind each answer is read on every request.
func (f *Fake) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+pathModels, f.serve(f.handleModels))
	mux.HandleFunc("POST "+pathChat, f.serve(f.handleChat))
	switch f.cfg.Profile {
	case ProfileVLLM:
		f.vllmRoutes(mux)
	case ProfileOllama:
		f.ollamaRoutes(mux)
	case ProfileOpaque:
	}
	// Every request is recorded, including one for a path the profile does not serve.
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.record(r)
		mux.ServeHTTP(w, r)
	})
}

// writeJSON answers 200 with v as JSON.
func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set(contentType, jsonType)
	_ = json.NewEncoder(w).Encode(v)
}

// handleModels is the OpenAI-compatible model list.
func (f *Fake) handleModels(w http.ResponseWriter, _ *http.Request) {
	cfg := f.config()
	data := make([]map[string]any, 0, len(cfg.Models))
	for _, m := range cfg.Models {
		entry := map[string]any{"id": m, keyObject: keyModel, "owned_by": "fake"}
		if cfg.ContextLength > 0 {
			entry["max_model_len"] = cfg.ContextLength
		}
		data = append(data, entry)
	}
	writeJSON(w, map[string]any{keyObject: "list", "data": data})
}

func (f *Fake) vllmRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET "+pathHealth, f.serve(func(http.ResponseWriter, *http.Request) {
		// a healthy engine answers 200 with no body
	}))
	mux.HandleFunc("GET "+pathSleep, f.serve(f.sleepEndpoint(f.handleIsSleeping)))
	mux.HandleFunc("POST "+pathDoSleep, f.serve(f.sleepEndpoint(f.setSleeping(true))))
	mux.HandleFunc("POST "+pathWake, f.serve(f.sleepEndpoint(f.setSleeping(false))))
	mux.HandleFunc("POST /collective_rpc", f.serve(f.sleepEndpoint(f.setSleeping(false))))
	mux.HandleFunc("GET "+pathMetrics, f.serve(f.handleMetrics))
}

// sleepEndpoint answers 404 when the server runs without sleep mode.
func (f *Fake) sleepEndpoint(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if f.config().NoSleepEndpoints {
			http.NotFound(w, r)
			return
		}
		h(w, r)
	}
}

func (f *Fake) handleIsSleeping(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, map[string]bool{"is_sleeping": f.config().Sleeping})
}

func (f *Fake) setSleeping(sleeping bool) http.HandlerFunc {
	return func(http.ResponseWriter, *http.Request) {
		f.Update(func(c *Config) { c.Sleeping = sleeping })
	}
}

// handleMetrics is a vLLM Prometheus page, or none, or text that is not one.
func (f *Fake) handleMetrics(w http.ResponseWriter, r *http.Request) {
	cfg := f.config()
	switch {
	case cfg.NoMetrics:
		http.NotFound(w, r)
	case cfg.MalformedMetrics:
		_, _ = fmt.Fprint(w, "vllm:num_requests_running {{{ not a number\n# TYPE broken\n")
	default:
		_, _ = fmt.Fprintf(w, "# TYPE vllm:num_requests_running gauge\nvllm:num_requests_running{model_name=\"m\"} %d.0\n"+
			"# TYPE vllm:num_requests_waiting gauge\nvllm:num_requests_waiting{model_name=\"m\"} %d.0\n"+
			"# TYPE vllm:kv_cache_usage_perc gauge\nvllm:kv_cache_usage_perc{model_name=\"m\"} %g\n",
			cfg.Running, cfg.Waiting, cfg.KVCache)
	}
}

func (f *Fake) ollamaRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET "+pathTags, f.serve(func(w http.ResponseWriter, _ *http.Request) {
		names := f.config().Models
		models := make([]map[string]any, 0, len(names))
		for _, m := range names {
			models = append(models, map[string]any{"name": m, "size": 1 << 30})
		}
		writeJSON(w, map[string]any{"models": models})
	}))
	mux.HandleFunc("GET "+pathPS, f.serve(func(w http.ResponseWriter, _ *http.Request) {
		cfg := f.config()
		models := make([]map[string]any, 0, len(cfg.Models))
		for _, m := range cfg.Models {
			if cfg.Loaded[m] {
				models = append(models, map[string]any{"name": m, "size_vram": 1 << 30, "size": 1 << 30})
			}
		}
		writeJSON(w, map[string]any{"models": models})
	}))
	mux.HandleFunc("POST "+pathGen, f.serve(f.handleGenerate))
}

// handleGenerate loads a model, or unloads it when keep_alive is 0.
func (f *Fake) handleGenerate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Model     string `json:"model"`
		KeepAlive any    `json:"keep_alive"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if !slices.Contains(f.config().Models, req.Model) {
		http.Error(w, `{"error":"model not found"}`, http.StatusNotFound)
		return
	}
	unload := req.KeepAlive == float64(0)
	f.Update(func(c *Config) {
		if c.Loaded == nil {
			c.Loaded = map[string]bool{}
		}
		c.Loaded[req.Model] = !unload
	})
	writeJSON(w, map[string]any{keyModel: req.Model, "done": true})
}

// handleChat is /v1/chat/completions: a text answer, a tool call when the
// request carries tools and the fake is set to call one, streamed when asked.
func (f *Fake) handleChat(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Model  string            `json:"model"`
		Stream bool              `json:"stream"`
		Tools  []json.RawMessage `json:"tools"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	cfg := f.config()
	if !slices.Contains(cfg.Models, req.Model) {
		w.WriteHeader(http.StatusNotFound)
		writeJSON(w, map[string]any{"error": map[string]any{"message": "model " + req.Model + " not found", "type": "not_found"}})
		return
	}
	message := chatMessage(cfg, len(req.Tools) > 0)
	if req.Stream {
		streamChat(w, req.Model, message)
		return
	}
	writeJSON(w, map[string]any{
		"id": "chatcmpl-fake", keyObject: "chat.completion", keyModel: req.Model,
		"choices": []any{map[string]any{"index": 0, "message": message, "finish_reason": finishReason(message)}},
		"usage":   map[string]int{"prompt_tokens": 8, "completion_tokens": 4, "total_tokens": 12},
	})
}

// chatMessage is the assistant message: a tool call or the reply text.
func chatMessage(cfg Config, withTools bool) map[string]any {
	if withTools && cfg.ToolCall != "" {
		return map[string]any{"role": "assistant", keyContent: nil, keyToolCalls: []any{map[string]any{
			"id": "call_fake", "type": "function",
			"function": map[string]string{"name": cfg.ToolCall, "arguments": "{}"},
		}}}
	}
	reply := cfg.Reply
	if reply == "" {
		reply = "ok"
	}
	return map[string]any{"role": "assistant", keyContent: reply}
}

func finishReason(message map[string]any) string {
	if _, ok := message[keyToolCalls]; ok {
		return keyToolCalls
	}
	return "stop"
}

// streamChat sends the message as server-sent events: one delta per word of
// text (or one for the tool call), a finish chunk, then [DONE].
func streamChat(w http.ResponseWriter, model string, message map[string]any) {
	w.Header().Set(contentType, "text/event-stream")
	deltas := deltasOf(message)
	for _, d := range deltas {
		writeChunk(w, model, d, nil)
	}
	writeChunk(w, model, map[string]any{}, finishReason(message))
	_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
}

func writeChunk(w http.ResponseWriter, model string, delta map[string]any, finish any) {
	chunk := map[string]any{
		"id": "chatcmpl-fake", keyObject: "chat.completion.chunk", keyModel: model,
		"choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": finish}},
	}
	raw, _ := json.Marshal(chunk)
	_, _ = fmt.Fprintf(w, "data: %s\n\n", raw)
	if fl, ok := w.(http.Flusher); ok {
		fl.Flush()
	}
}

// deltasOf splits the message into stream deltas: one per word of text, or one for the tool call.
func deltasOf(message map[string]any) []map[string]any {
	text, ok := message[keyContent].(string)
	if !ok {
		return []map[string]any{{keyToolCalls: message[keyToolCalls]}}
	}
	words := strings.SplitAfter(text, " ")
	deltas := make([]map[string]any, 0, len(words))
	for _, word := range words {
		deltas = append(deltas, map[string]any{keyContent: word})
	}
	return deltas
}
