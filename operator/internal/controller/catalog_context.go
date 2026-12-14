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

// catalog_context.go decides the context a catalog entry states, and which
// discovered models a derived copy hides.
package controller

import (
	aiv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// ollamaDefaultContext is the window Ollama serves a request at when neither the
// model's Modelfile nor the server's OLLAMA_CONTEXT_LENGTH sets one: Ollama's
// documented default of 4096 tokens. An Ollama that picks a larger default is
// understated, never overstated, so the catalog does not promise more than is served.
const ollamaDefaultContext = 4096

// servedContext is the context the catalog states for a model in tokens. An engine that
// serves at the model's native window states it. Ollama serves an OpenAI-compatible
// request at the runner's window and Kubemoot sends no num_ctx, so the entry states, in
// order, the num_ctx the model's own Modelfile sets, the server's OLLAMA_CONTEXT_LENGTH
// (status.capacity.contextLength), then Ollama's default; never more than the native
// window the model supports. A Model object's contextLength still overrides it.
func servedContext(server *aiv1alpha1.ModelServer, f catalogFacts) int {
	if !f.ServedAtServerWindow {
		return f.ContextLength
	}
	window := f.NumCtx
	if window <= 0 && server != nil && server.Status.Capacity != nil {
		window = server.Status.Capacity.ContextLength
	}
	if window <= 0 {
		window = ollamaDefaultContext
	}
	if f.ContextLength > 0 && window > f.ContextLength {
		window = f.ContextLength
	}
	return window
}

// hiddenParents are the discovered models a derived copy replaces: the parent of a
// model that declares its own context (a Modelfile num_ctx, or a Model object's
// contextLength). Without it the copy and its parent tie in scoring and name order
// picks the parent, so a person's own `ollama create` would never be used. The parent
// stays out of the catalog while the copy is listed, and returns when the copy goes. A parent
// with a Model object of its own is named explicitly, and an explicit name wins: it stays.
func hiddenParents(byName map[string]catalogFacts, models map[string]*aiv1alpha1.Model) map[string]bool {
	hidden := map[string]bool{}
	for name, f := range byName {
		if f.Parent == "" || !declaresContext(f, models[name]) {
			continue
		}
		parent, ok := lookupModel(byName, f.Parent)
		if !ok || parent == name || models[parent] != nil {
			continue // a parent that has a Model object of its own is named explicitly: it stays
		}
		hidden[parent] = true
	}
	return hidden
}

// declaresContext is true when the model's own definition, or its Model object, sets a context.
func declaresContext(f catalogFacts, m *aiv1alpha1.Model) bool {
	return f.NumCtx > 0 || (m != nil && m.Spec.ContextLength > 0)
}

// lookupModel finds a model by the name another model gives it as its parent, which
// Ollama may write with or without the implicit ":latest" tag.
func lookupModel(byName map[string]catalogFacts, name string) (string, bool) {
	for listed := range byName {
		if aiv1alpha1.SameModel(listed, name) {
			return listed, true
		}
	}
	return "", false
}
