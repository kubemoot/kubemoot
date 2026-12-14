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

// catalog.go builds the cluster's model catalog. A ModelServer publishes its
// part of it in status.models: what its engine reports about the models it has,
// merged with the Model objects in the server's namespace that name them. The
// merge is pure so every rule of it is a unit test.
package controller

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	aiv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

const (
	// conditionTypeCatalogSizeKnown is the ModelServer condition that says
	// whether every model in the server's catalog has a size class.
	conditionTypeCatalogSizeKnown = "CatalogSizeKnown"
	reasonAllSizesKnown           = "AllSizesKnown"
	reasonSizeUnknown             = "SizeUnknown"
)

// catalogFacts is what a server's engine said about one model.
type catalogFacts struct {
	Name    string
	Present bool
	// Source is where ParameterCount came from (an aiv1alpha1.CatalogSource*).
	Source         string
	ParameterCount int64
	ContextLength  int
	Capabilities   []string
	Family         string
	// Embedding is true for a model that only embeds; it never joins the catalog.
	Embedding bool
	// EmbeddingDimensions is the vector size of an embedding model, 0 when unknown.
	EmbeddingDimensions int32
	// Build is which weights the model is, when the engine or its declaration says.
	Build *aiv1alpha1.ModelBuild
	// Serving is how the model is served, when the engine's declaration says.
	Serving *aiv1alpha1.ModelServing
	// ServedAtServerWindow is true for an engine that serves a request at its own window,
	// not at the model's native ContextLength (Ollama): the entry's context is then the
	// window the server serves, see servedContext.
	ServedAtServerWindow bool
	// NumCtx is the window the model's own definition sets (an Ollama Modelfile num_ctx),
	// 0 when it sets none. It is the model's declared context.
	NumCtx int
	// Parent is the model this one was created from, "" for a pulled model.
	Parent string
}

// catalogModelName is the name a Model's model has on the server's engine: the
// Ollama tag for an ollama server, the served name for a vLLM one.
func catalogModelName(server *aiv1alpha1.ModelServer, m *aiv1alpha1.Model) string {
	if server.Spec.Type == aiv1alpha1.ServerTypeVLLM {
		return m.Spec.Model
	}
	return m.OllamaTag()
}

// catalogModels are the Model objects that belong to the server's catalog:
// those in the server's namespace that name it and are not being deleted.
func catalogModels(server *aiv1alpha1.ModelServer, all []aiv1alpha1.Model) map[string]*aiv1alpha1.Model {
	out := map[string]*aiv1alpha1.Model{}
	for i := range all {
		m := &all[i]
		if m.Namespace != server.Namespace || m.Spec.ServerRef != server.Name || !m.DeletionTimestamp.IsZero() {
			continue
		}
		if name := catalogModelName(server, m); name != "" && catalogModelBefore(m, out[name]) {
			out[name] = m
		}
	}
	return out
}

// catalogModelBefore reports whether m should speak for its model instead of the
// Model already chosen (nil for none): a disabled Model wins, so a duplicate can
// never re-admit a model its owner disabled; otherwise the older one, then the
// lower name, so the choice does not depend on list order.
func catalogModelBefore(m, chosen *aiv1alpha1.Model) bool {
	switch {
	case chosen == nil:
		return true
	case m.Spec.Disabled != chosen.Spec.Disabled:
		return m.Spec.Disabled
	case !m.CreationTimestamp.Equal(&chosen.CreationTimestamp):
		return m.CreationTimestamp.Before(&chosen.CreationTimestamp)
	}
	return m.Name < chosen.Name
}

// buildCatalog merges what the engine reported (facts) with the server's Model
// objects into the server's catalog entries, sorted by name. The Model wins
// wherever it speaks; a disabled Model removes its model; an embedding-only model
// is never admitted. A model that has a Model object but is not reported is
// listed as not present.
func buildCatalog(server *aiv1alpha1.ModelServer, facts []catalogFacts, models map[string]*aiv1alpha1.Model) []aiv1alpha1.CatalogModel {
	models = byListedName(server, facts, models)
	byName := map[string]catalogFacts{}
	for _, f := range facts {
		byName[f.Name] = f
	}
	for name := range models {
		if _, ok := byName[name]; !ok {
			byName[name] = catalogFacts{Name: name, Source: aiv1alpha1.CatalogSourceNone}
		}
	}
	hidden := hiddenParents(byName, models)
	var out []aiv1alpha1.CatalogModel
	for name, f := range byName {
		m := models[name]
		if f.Embedding || (m != nil && m.Spec.Disabled) || hidden[name] {
			continue
		}
		out = append(out, mergeEntry(server, f, m))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// byListedName re-keys an Ollama server's Models to the names the engine's facts list them
// under: a Model written without a tag (phi4-mini) is the model listed as phi4-mini:latest.
// Without it the Model never joins the entry for its download and the catalog shows the
// model twice, one of them never present. A Model no fact names keeps its own name, and
// another engine's names are served names that stay as written.
func byListedName(server *aiv1alpha1.ModelServer, facts []catalogFacts, models map[string]*aiv1alpha1.Model) map[string]*aiv1alpha1.Model {
	if server.Spec.Type == aiv1alpha1.ServerTypeVLLM || len(models) == 0 {
		return models
	}
	listed := make(map[string]string, len(facts)) // normalized name -> the name the engine lists
	for _, f := range facts {
		listed[aiv1alpha1.NormalizeModelName(f.Name)] = f.Name
	}
	out := make(map[string]*aiv1alpha1.Model, len(models))
	for name, m := range models { // a Model written exactly as listed wins over a spelling of it
		if listed[aiv1alpha1.NormalizeModelName(name)] == name || !isListedAs(listed, name) {
			out[name] = m
		}
	}
	addSpellings(out, listed, models)
	return out
}

// addSpellings adds each Model written differently from its listed name (phi4-mini for
// phi4-mini:latest) under the listed name, unless a Model already holds that name.
func addSpellings(out map[string]*aiv1alpha1.Model, listed map[string]string, models map[string]*aiv1alpha1.Model) {
	for name, m := range models {
		as, ok := listed[aiv1alpha1.NormalizeModelName(name)]
		if !ok || as == name {
			continue
		}
		if _, taken := out[as]; !taken {
			out[as] = m
		}
	}
}

// isListedAs reports whether the engine lists the model under some spelling.
func isListedAs(listed map[string]string, name string) bool {
	_, ok := listed[aiv1alpha1.NormalizeModelName(name)]
	return ok
}

// mergeEntry is the catalog entry for one model: the engine's facts overlaid by
// the Model object m, if any.
func mergeEntry(server *aiv1alpha1.ModelServer, f catalogFacts, m *aiv1alpha1.Model) aiv1alpha1.CatalogModel {
	e := aiv1alpha1.CatalogModel{
		Name:           f.Name,
		Present:        f.Present,
		Source:         f.Source,
		ParameterCount: f.ParameterCount,
		ContextLength:  servedContext(server, f),
		Capabilities:   normalizeAbilities(f.Capabilities),
		Build:          f.Build,
		Serving:        f.Serving,
	}
	if e.Source == "" {
		e.Source = aiv1alpha1.CatalogSourceNone
	}
	if m != nil {
		overlayModel(&e, m)
	}
	e.Labels = entryLabels(server, f.Family, &e, m)
	e.Size = e.Labels[aiv1alpha1.LabelSize]
	return e
}

// overlayModel applies what a Model object declares onto an entry.
func overlayModel(e *aiv1alpha1.CatalogModel, m *aiv1alpha1.Model) {
	e.ModelRef = m.Namespace + "/" + m.Name
	e.AcceleratorMemoryMiB = m.Spec.AcceleratorMemory()
	e.VRAMMib = e.AcceleratorMemoryMiB // deprecated name, kept for one release
	if n, ok := aiv1alpha1.ParseParameterCount(m.Spec.Parameters); ok {
		e.ParameterCount, e.Source = n, aiv1alpha1.CatalogSourceModel
	}
	if m.Spec.ContextLength > 0 {
		e.ContextLength = m.Spec.ContextLength
	}
	if caps := normalizeAbilities(m.Spec.Capabilities); len(caps) > 0 {
		e.Capabilities = caps
	}
	e.Build = overlayBuild(e.Build, m)
	e.Serving = overlayServing(e.Serving, m)
}

// overlayServing applies what a Model declares about serving onto the declared
// serving of the engine's own declaration: the Model wins field by field, and its
// quantization is the structured field or the free text it parses to.
func overlayServing(s *aiv1alpha1.ModelServing, m *aiv1alpha1.Model) *aiv1alpha1.ModelServing {
	var out aiv1alpha1.ModelServing
	if s != nil {
		out = *s
	}
	if n := m.Spec.MaxConcurrentSequences; n > 0 {
		out.MaxConcurrentSequences = n
	}
	if p := m.Spec.KVCachePrecision; p != "" {
		out.KVCachePrecision = p
	}
	if q, ok := m.Spec.EffectiveQuantization(); ok {
		out.Quantization = &q
	}
	if out.IsZero() {
		return nil
	}
	return &out
}

// entryLabels are the labels scheduling rules match for an entry: the derived
// ones, then every label on the Model object (so the owner's label wins, the size
// override included).
func entryLabels(server *aiv1alpha1.ModelServer, family string, e *aiv1alpha1.CatalogModel, m *aiv1alpha1.Model) map[string]string {
	labels := map[string]string{aiv1alpha1.LabelEngine: string(server.Spec.Type)}
	if size := aiv1alpha1.SizeClassFor(e.ParameterCount); size != "" {
		labels[aiv1alpha1.LabelSize] = size
	}
	if e.ContextLength > 0 {
		labels[aiv1alpha1.LabelContextTokens] = strconv.Itoa(e.ContextLength)
	}
	if family != "" {
		labels[aiv1alpha1.LabelFamily] = family
	}
	for _, c := range e.Capabilities {
		labels[aiv1alpha1.CapabilityLabelPrefix+c] = "true"
	}
	if m != nil {
		overlayLabels(labels, m.Labels)
	}
	return labels
}

// overlayLabels copies the Model's labels over the derived ones. A kubemoot.ai/size
// label that is not one of the three classes is ignored, so the derived class (or
// none) stands.
func overlayLabels(labels, owner map[string]string) {
	for k, v := range owner {
		if k == aiv1alpha1.LabelSize && !validSize(v) {
			continue
		}
		labels[k] = v
	}
}

// validSize reports whether s is one of the size classes.
func validSize(s string) bool {
	return s == aiv1alpha1.SizeSmall || s == aiv1alpha1.SizeMedium || s == aiv1alpha1.SizeLarge
}

// normalizeAbilities lower-cases, trims, de-duplicates and sorts ability names.
func normalizeAbilities(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, c := range in {
		c = strings.ToLower(strings.TrimSpace(c))
		if c != "" && !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	sort.Strings(out)
	return out
}

// buildEmbeddingCatalog lists the embedding-only models the engine reported as
// present, sorted by name. They are not catalog entries for chat scheduling; an
// EmbeddingModel without a serverRef binds through this list.
func buildEmbeddingCatalog(facts []catalogFacts) []aiv1alpha1.EmbeddingCatalogModel {
	var out []aiv1alpha1.EmbeddingCatalogModel
	for _, f := range facts {
		if f.Embedding && f.Present {
			out = append(out, aiv1alpha1.EmbeddingCatalogModel{Name: f.Name, Dimensions: f.EmbeddingDimensions})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// entriesWithoutSize lists the catalog entries that have no size class.
func entriesWithoutSize(entries []aiv1alpha1.CatalogModel) []string {
	var names []string
	for _, e := range entries {
		if e.Size == "" {
			names = append(names, e.Name)
		}
	}
	return names
}

// setCatalogSizeCondition records on the server whether every catalog entry has
// a size, naming the ones that do not so the owner can declare spec.parameters.
func setCatalogSizeCondition(server *aiv1alpha1.ModelServer) {
	unknown := entriesWithoutSize(server.Status.Models)
	cond := metav1.Condition{
		Type:    conditionTypeCatalogSizeKnown,
		Status:  metav1.ConditionTrue,
		Reason:  reasonAllSizesKnown,
		Message: "Every model in the catalog has a size class",
	}
	if len(unknown) > 0 {
		cond.Status, cond.Reason = metav1.ConditionFalse, reasonSizeUnknown
		cond.Message = fmt.Sprintf("No size for %s: set spec.parameters on a Model for each; a rule that requires a size excludes them", strings.Join(unknown, ", "))
	}
	meta.SetStatusCondition(&server.Status.Conditions, cond)
}
