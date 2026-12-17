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

package promptlayers

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// Layer is where a prompt file comes from. A higher layer replaces a lower one by file name.
type Layer string

// The layers, lowest first. A module with no layer is a crew module.
const (
	LayerBase  Layer = "base"
	LayerMoot  Layer = "moot"
	LayerCrew  Layer = "crew"
	LayerAgent Layer = "agent"
)

var layerRank = map[Layer]int{LayerBase: 0, LayerMoot: 1, LayerCrew: 2, LayerAgent: 3}

// ParseLayer reads the kubemoot.ai/layer label value; an unset or unknown value is the crew layer.
func ParseLayer(label string) Layer {
	if _, ok := layerRank[Layer(label)]; ok {
		return Layer(label)
	}
	return LayerCrew
}

// Module is one PromptModule as the merge sees it.
type Module struct {
	Name    string
	File    string // spec.file; empty means Name + ".md"
	Use     string // spec.use; empty means the frontmatter's, else system
	Order   int32
	Layer   Layer
	Default bool // Kubemoot's default for its file: it yields to a module of the same layer and file
	Content string
}

// File is one prompt file after the merge.
type File struct {
	Name   string
	Use    Use
	Layer  Layer
	Module string
	Order  int32
	Meta   Meta
	Body   string
}

// Source says where one file of the effective prompt came from: the entry of layers.json.
type Source struct {
	Layer  Layer  `json:"layer"`
	Module string `json:"module"`
	Use    Use    `json:"use"`
}

// FileName is the file a module provides.
func (m Module) FileName() string {
	if m.File != "" {
		return m.File
	}
	return m.Name + ".md"
}

// Resolve turns a module into the file it provides. A module with no spec.file is a legacy
// module: its content is the body as written, and it is a system file.
func (m Module) Resolve() (File, error) {
	f := File{Name: m.FileName(), Use: UseSystem, Layer: m.layer(), Module: m.Name, Order: m.Order, Body: m.Content}
	if m.File != "" {
		if err := ValidateFileName(m.File); err != nil {
			return f, fmt.Errorf("module %s: %w", m.Name, err)
		}
		meta, body, err := ParseFile(m.Content)
		if err != nil {
			return f, fmt.Errorf("module %s, file %s: %w", m.Name, m.File, err)
		}
		f.Meta, f.Body = meta, body
		m.Use = firstNonEmpty(m.Use, meta.Use)
	}
	use, err := ParseUse(m.Use)
	if err != nil {
		return f, fmt.Errorf("module %s: %w", m.Name, err)
	}
	f.Use = use
	return f, nil
}

func (m Module) layer() Layer {
	if m.Layer == "" {
		return LayerCrew
	}
	return m.Layer
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// Merge builds the files of the policy ConfigMap that prompts fill: system.txt (the system
// files joined by layer, then order, then module name, a blank line between them), every turn,
// tool and schema file under its own name, and layers.json. The same file name in a higher
// layer replaces the lower one. Two modules of one layer that give the same file are an error,
// unless one is a Default, which yields.
func Merge(modules []Module) (map[string]string, error) {
	chosen, err := choose(modules)
	if err != nil {
		return nil, err
	}
	out := map[string]string{SystemKey: joinSystem(chosen)}
	sources := make(map[string]Source, len(chosen))
	for name, f := range chosen {
		sources[name] = Source{Layer: f.Layer, Module: f.Module, Use: f.Use}
		if f.Use != UseSystem {
			out[name] = f.Body
		}
	}
	raw, err := json.Marshal(sources)
	if err != nil {
		return nil, fmt.Errorf("writing %s: %w", LayersKey, err)
	}
	out[LayersKey] = string(raw)
	return out, nil
}

// choose picks, for each file name, the file of the highest layer.
func choose(modules []Module) (map[string]File, error) {
	chosen := map[string]File{}
	defaults := map[string]bool{}
	for _, m := range modules {
		f, err := m.Resolve()
		if err != nil {
			return nil, err
		}
		prev, seen := chosen[f.Name]
		if !seen || layerRank[f.Layer] > layerRank[prev.Layer] {
			chosen[f.Name], defaults[f.Name] = f, m.Default
			continue
		}
		if f.Layer != prev.Layer {
			continue
		}
		switch {
		case defaults[f.Name] && !m.Default:
			chosen[f.Name], defaults[f.Name] = f, false
		case m.Default:
		default:
			return nil, fmt.Errorf("modules %s and %s both give file %s in the %s layer", prev.Module, f.Module, f.Name, f.Layer)
		}
	}
	return chosen, nil
}

func joinSystem(chosen map[string]File) string {
	var files []File
	for _, f := range chosen {
		if f.Use == UseSystem {
			files = append(files, f)
		}
	}
	sort.Slice(files, func(i, j int) bool { return lessSystem(files[i], files[j]) })
	parts := make([]string, len(files))
	for i, f := range files {
		parts[i] = f.Body
	}
	return strings.Join(parts, "\n\n")
}

func lessSystem(a, b File) bool {
	if a.Layer != b.Layer {
		return layerRank[a.Layer] < layerRank[b.Layer]
	}
	if a.Order != b.Order {
		return a.Order < b.Order
	}
	if a.Module != b.Module {
		return a.Module < b.Module
	}
	return a.Name < b.Name
}
