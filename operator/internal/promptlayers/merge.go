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

// The layers, lowest first: base, the MootArchetype, the Moot, the CrewArchetype, the crew, the agent. A
// module with no layer is a crew module.
const (
	LayerBase          Layer = "base"
	LayerMootArchetype Layer = "moot-archetype"
	LayerMoot          Layer = "moot"
	LayerCrewArchetype Layer = "crew-archetype"
	LayerCrew          Layer = "crew"
	LayerAgent         Layer = "agent"
)

var layerRank = map[Layer]int{
	LayerBase: 0, LayerMootArchetype: 1, LayerMoot: 2, LayerCrewArchetype: 3, LayerCrew: 4, LayerAgent: 5,
}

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
	Default bool   // Kubemoot's default for its file: it yields to a module of the same layer and file
	Role    string // the discussion role a CrewArchetype file is written for; empty names no role
	Content string
}

// File is one prompt file after the merge.
type File struct {
	Name   string
	Use    Use
	Layer  Layer
	Module string
	Order  int32
	Role   string
	Meta   Meta
	Body   string
}

// Source says where one file of the effective prompt came from: the entry of layers.json.
type Source struct {
	Layer  Layer  `json:"layer"`
	Module string `json:"module"`
	Use    Use    `json:"use"`
	Role   string `json:"role,omitempty"`
	// Position is the place of a system file in system.txt, from 1, taken from the list the join uses; a
	// turn, tool or schema file has none. The dashboard numbers the files by it and never sorts them itself.
	Position int `json:"position,omitempty"`
}

// LegacyPrefix starts the key of a module with no spec.file. A legacy module is a system file that
// only joins system.txt; its key can never be the name of a base turn, tool or schema file, so a
// module that happens to be named ratify cannot replace ratify.md.
const LegacyPrefix = "legacy/"

// FileName is the file a module provides: spec.file, else the internal key legacy/<module name>.md.
// The legacy key names a module in the merge and in layers.json only: a legacy module is always a system
// file, so it is joined into system.txt and never written as a ConfigMap key of its own.
func (m Module) FileName() string {
	if m.File != "" {
		return m.File
	}
	return LegacyPrefix + m.Name + ".md"
}

// Resolve turns a module into the file it provides. A module with no spec.file is a legacy
// module: its content is the body as written, and it is a system file.
func (m Module) Resolve() (File, error) {
	f := File{Name: m.FileName(), Use: UseSystem, Layer: m.layer(), Module: m.Name, Order: m.Order, Role: m.Role, Body: m.Content}
	if m.File == "" {
		// A legacy module is always a system file, whatever spec.use says: its key has a "/" and is never a ConfigMap key.
		return f, nil
	}
	if err := ValidateFileName(m.File); err != nil {
		return f, fmt.Errorf("module %s: %w", m.Name, err)
	}
	meta, body, err := ParseFile(m.Content)
	if err != nil {
		return f, fmt.Errorf("module %s, file %s: %w", m.Name, m.File, err)
	}
	f.Meta, f.Body = meta, body
	m.Use = firstNonEmpty(m.Use, meta.Use)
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

// Rejection is a module the merge left out, and why. The other modules still merge, so one bad
// module of a Moot cannot fail every agent of its namespace.
type Rejection struct {
	Module string
	Reason string
}

// Result is the merge of the layers: the prompt keys of the policy ConfigMap and the modules left out.
type Result struct {
	Data     map[string]string
	Rejected []Rejection
}

// Merge builds the files of the policy ConfigMap that prompts fill: system.txt (the system files
// joined by layer, then order, then module name, a blank line between them), every turn, tool
// and schema file under its own name, and layers.json. The same file name in a higher layer
// replaces the lower one. A module whose file or frontmatter cannot be read, or that replaces a
// base file and changes what the runtime depends on in it, is left out and listed in Rejected.
// Two modules of one layer that give the same file are an error, unless one is a Default, which
// yields; of two Defaults the lower module name stays.
func Merge(modules []Module) (Result, error) {
	chosen, rejected, err := choose(modules)
	if err != nil {
		return Result{}, err
	}
	system := systemFiles(chosen)
	out := map[string]string{SystemKey: joinFiles(system)}
	positions := make(map[string]int, len(system))
	for i, f := range system {
		positions[f.Name] = i + 1
	}
	sources := make(map[string]Source, len(chosen))
	for name, f := range chosen {
		sources[name] = Source{Layer: f.Layer, Module: f.Module, Use: f.Use, Role: f.Role, Position: positions[name]}
		if f.Use != UseSystem {
			out[name] = f.Body
		}
	}
	raw, err := json.Marshal(sources)
	if err != nil {
		return Result{}, fmt.Errorf("writing %s: %w", LayersKey, err)
	}
	out[LayersKey] = string(raw)
	return Result{Data: out, Rejected: rejected}, nil
}

type candidate struct {
	file Module
	f    File
}

// choose picks, for each file name, the file of the highest layer among the modules that are fit.
func choose(modules []Module) (map[string]File, []Rejection, error) {
	fit, rejected := fitModules(modules)
	chosen := map[string]File{}
	defaults := map[string]bool{}
	for _, c := range fit {
		prev, seen := chosen[c.f.Name]
		take := !seen
		if seen {
			var err error
			if take, err = replaces(prev, defaults[c.f.Name], c.f, c.file.Default); err != nil {
				return nil, nil, err
			}
		}
		if take {
			chosen[c.f.Name] = c.f
			defaults[c.f.Name] = c.file.Default
		}
	}
	return chosen, rejected, nil
}

// replaces says whether f takes the place of prev, which was chosen first for the same file name.
// A higher layer wins; within a layer a file written for a role wins over one that names no role. In one layer a Default yields to a module that is not one, of two Defaults
// the lower module name stays, and two modules that are not Defaults are an error.
func replaces(prev File, prevDefault bool, f File, isDefault bool) (bool, error) {
	if rankOf(f) != rankOf(prev) {
		return rankOf(f) > rankOf(prev), nil
	}
	switch {
	case prevDefault && isDefault:
		return f.Module < prev.Module, nil
	case prevDefault:
		return true, nil
	case isDefault:
		return false, nil
	}
	return false, fmt.Errorf("modules %s and %s both give file %s in the %s layer", prev.Module, f.Module, f.Name, f.Layer)
}

// fitModules resolves each module and leaves out the ones that cannot be read or that replace a
// base file unfit.
func fitModules(modules []Module) ([]candidate, []Rejection) {
	var resolved []candidate
	var rejected []Rejection
	base := map[string]File{}
	for _, m := range modules {
		f, err := m.Resolve()
		if err != nil {
			rejected = append(rejected, Rejection{Module: m.Name, Reason: err.Error()})
			continue
		}
		resolved = append(resolved, candidate{m, f})
		if f.Layer == LayerBase {
			base[f.Name] = f
		}
	}
	fit := resolved[:0:0]
	for _, c := range resolved {
		if err := checkAgainstBase(c.f, base); err != nil {
			rejected = append(rejected, Rejection{Module: c.f.Module, Reason: err.Error()})
			continue
		}
		fit = append(fit, c)
	}
	return fit, rejected
}

// checkAgainstBase is the override check for a module above the base layer that replaces a base file.
func checkAgainstBase(f File, base map[string]File) error {
	if f.Layer == LayerBase || strings.HasPrefix(f.Name, LegacyPrefix) {
		return nil
	}
	b, ok := base[f.Name]
	if !ok {
		return nil
	}
	return CheckOverride(b, f)
}

// rankOf orders files for replacement: the layer, then a role file above a file with no role.
func rankOf(f File) int {
	rank := layerRank[f.Layer] * 2
	if f.Role != "" {
		rank++
	}
	return rank
}

// systemFiles are the system files in the order system.txt joins them: the one list the join and the
// positions in layers.json both come from.
func systemFiles(chosen map[string]File) []File {
	var files []File
	for _, f := range chosen {
		if f.Use == UseSystem {
			files = append(files, f)
		}
	}
	sort.Slice(files, func(i, j int) bool { return lessSystem(files[i], files[j]) })
	return files
}

func joinFiles(files []File) string {
	parts := make([]string, len(files))
	for i, f := range files {
		parts[i] = f.Body
	}
	return strings.Join(parts, "\n\n")
}

func lessSystem(a, b File) bool {
	if rankOf(a) != rankOf(b) {
		return rankOf(a) < rankOf(b)
	}
	if a.Order != b.Order {
		return a.Order < b.Order
	}
	if a.Module != b.Module {
		return a.Module < b.Module
	}
	return a.Name < b.Name
}
