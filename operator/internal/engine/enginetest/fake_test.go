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
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	aiv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

const (
	chatBody     = `{"model":"qwen3:14b","messages":[{"role":"user","content":"hi"}]`
	toolsField   = `,"tools":[{"type":"function","function":{"name":"get_time"}}]`
	testDeadline = 10 * time.Second
)

func opaqueFake(t *testing.T, mutate func(*Config)) *Fake {
	t.Helper()
	cfg := Config{Profile: ProfileOpaque, Models: []string{ConformanceModel}}
	if mutate != nil {
		mutate(&cfg)
	}
	return New(t, cfg)
}

func post(t *testing.T, f *Fake, path, body string) (int, string) {
	t.Helper()
	resp, err := f.Client().Post(f.URL+path, jsonType, strings.NewReader(body))
	if err != nil {
		t.Fatalf("POST %s: %v", path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(raw)
}

func TestChatAnswersWithText(t *testing.T) {
	f := opaqueFake(t, func(c *Config) { c.Reply = "hello" })
	status, body := post(t, f, pathChat, chatBody+"}")
	if status != http.StatusOK || !strings.Contains(body, `"content":"hello"`) || !strings.Contains(body, `"finish_reason":"stop"`) {
		t.Errorf("status %d, body %s", status, body)
	}
}

func TestChatCallsTheToolWhenTheRequestCarriesTools(t *testing.T) {
	f := opaqueFake(t, func(c *Config) { c.ToolCall = "get_time" })
	_, withTools := post(t, f, pathChat, chatBody+toolsField+"}")
	if !strings.Contains(withTools, `"name":"get_time"`) || !strings.Contains(withTools, `"finish_reason":"tool_calls"`) {
		t.Errorf("a request with tools should get a tool call: %s", withTools)
	}
	_, without := post(t, f, pathChat, chatBody+"}")
	if strings.Contains(without, "tool_calls") {
		t.Errorf("a request without tools must not get a tool call: %s", without)
	}
}

func TestChatStreamsServerSentEvents(t *testing.T) {
	f := opaqueFake(t, func(c *Config) { c.Reply = "one two three" })
	_, body := post(t, f, pathChat, chatBody+`,"stream":true}`)
	var chunks int
	sc := bufio.NewScanner(strings.NewReader(body))
	for sc.Scan() {
		if strings.HasPrefix(sc.Text(), "data: {") {
			chunks++
			var v map[string]any
			if err := json.Unmarshal([]byte(strings.TrimPrefix(sc.Text(), "data: ")), &v); err != nil {
				t.Errorf("chunk is not JSON: %v", err)
			}
		}
	}
	if chunks != 4 { // three words and the finish chunk
		t.Errorf("chunks = %d, want 4 in %q", chunks, body)
	}
	if !strings.HasSuffix(strings.TrimSpace(body), "data: [DONE]") {
		t.Errorf("stream does not end with [DONE]: %q", body)
	}
}

func TestStreamedToolCall(t *testing.T) {
	f := opaqueFake(t, func(c *Config) { c.ToolCall = "get_time" })
	_, body := post(t, f, pathChat, chatBody+toolsField+`,"stream":true}`)
	if !strings.Contains(body, `"name":"get_time"`) || !strings.Contains(body, `"finish_reason":"tool_calls"`) {
		t.Errorf("streamed tool call missing: %q", body)
	}
}

func TestChatRejectsAnUnknownModelAndBadJSON(t *testing.T) {
	f := opaqueFake(t, nil)
	if status, _ := post(t, f, pathChat, `{"model":"nope"}`); status != http.StatusNotFound {
		t.Errorf("unknown model: status %d, want 404", status)
	}
	if status, _ := post(t, f, pathChat, `{not json`); status != http.StatusBadRequest {
		t.Errorf("bad JSON: status %d, want 400", status)
	}
}

func TestOpaqueProfileServesNoEngineEndpoints(t *testing.T) {
	f := opaqueFake(t, nil)
	for _, path := range []string{pathHealth, pathMetrics, pathSleep, pathPS} {
		resp, err := f.Client().Get(f.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("GET %s: status %d, want 404 for an opaque server", path, resp.StatusCode)
		}
	}
}

func TestFailureIsInjectedPerPathAndForAll(t *testing.T) {
	f := opaqueFake(t, func(c *Config) {
		c.Fail = map[string]int{pathModels: http.StatusTeapot}
		c.FailAll = http.StatusBadGateway
	})
	if status, _ := post(t, f, pathChat, `{}`); status != http.StatusBadGateway {
		t.Errorf("POST %s: status %d, want 502 from FailAll", pathChat, status)
	}
	resp, err := f.Client().Get(f.URL + pathModels)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusTeapot {
		t.Errorf("GET %s: status %d, want 418", pathModels, resp.StatusCode)
	}
}

func TestHoldBlocksUntilReleasedAndWaitForSeesTheRequest(t *testing.T) {
	f := opaqueFake(t, nil)
	release := f.Hold(pathModels)
	ctx, cancel := context.WithTimeout(context.Background(), testDeadline)
	defer cancel()
	answered := make(chan int, 1)
	go func() {
		resp, err := f.Client().Get(f.URL + pathModels)
		if err != nil {
			answered <- -1
			return
		}
		_ = resp.Body.Close()
		answered <- resp.StatusCode
	}()
	if err := f.WaitFor(ctx, func(r []string) bool { return len(r) == 1 }); err != nil {
		t.Fatal(err)
	}
	select {
	case code := <-answered:
		t.Fatalf("answered %d while held", code)
	default:
	}
	release()
	release() // releasing twice is harmless
	if code := <-answered; code != http.StatusOK {
		t.Errorf("status after release = %d", code)
	}
}

func TestWaitForEndsWhenTheContextEnds(t *testing.T) {
	f := opaqueFake(t, nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := f.WaitFor(ctx, func([]string) bool { return false }); err == nil {
		t.Error("WaitFor returned nil for a condition that never held")
	}
}

func TestVLLMProfileReportsAndChangesState(t *testing.T) {
	f := New(t, Config{Profile: ProfileVLLM, Models: []string{ConformanceModel}, Running: 2, Waiting: 1, KVCache: 0.5})
	resp, err := f.Client().Get(f.URL + pathMetrics)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if !strings.Contains(string(raw), "vllm:num_requests_running{model_name=\"m\"} 2.0") {
		t.Errorf("metrics page: %s", raw)
	}
	if status, _ := post(t, f, pathDoSleep, ""); status != http.StatusOK || !f.config().Sleeping {
		t.Errorf("POST /sleep: status %d, sleeping %v", status, f.config().Sleeping)
	}
	f.Update(func(c *Config) { c.NoSleepEndpoints = true })
	if status, _ := post(t, f, pathWake, ""); status != http.StatusNotFound {
		t.Errorf("without sleep endpoints /wake_up answers %d, want 404", status)
	}
}

func TestOpaqueAdapterReadsOnlyTheModelList(t *testing.T) {
	f := opaqueFake(t, func(c *Config) { c.ContextLength = 4096 })
	snap, err := NewOpaque(f.Client()).Probe(context.Background(), aiv1alpha1.ModelServerSpec{Endpoint: f.URL + "/"})
	if err != nil {
		t.Fatal(err)
	}
	if snap.ContextLengths[ConformanceModel] != 4096 || snap.LoadedKnown || snap.MetricsRead {
		t.Errorf("snapshot %+v: want the context window and no loaded or metrics knowledge", snap)
	}
	if reqs := f.Requests(); len(reqs) != 1 || reqs[0] != "GET "+pathModels {
		t.Errorf("requests = %v, want only the model list", reqs)
	}
}

func TestOpaqueAdapterRefusesAnAnswerThatIsNotAModelList(t *testing.T) {
	f := opaqueFake(t, nil)
	f.Update(func(c *Config) { c.Fail = map[string]int{pathModels: http.StatusServiceUnavailable} })
	spec := aiv1alpha1.ModelServerSpec{Endpoint: f.URL}
	if _, err := NewOpaque(f.Client()).Probe(context.Background(), spec); err == nil {
		t.Error("a 503 is not a model list")
	}
	if _, err := opaqueSnapshot([]byte("not json")); err == nil {
		t.Error("text is not a model list")
	}
	if _, err := NewOpaque(f.Client()).Probe(context.Background(), aiv1alpha1.ModelServerSpec{Endpoint: "http://bad host"}); err == nil {
		t.Error("an unusable endpoint must fail")
	}
}
