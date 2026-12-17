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

// Package promptlayers holds the rules by which prompt files from several layers (base, moot,
// crew, agent, and the two archetype layers) become the files one agent reads: the file-name and frontmatter rules, the
// merge, and the check a file that replaces a base file must pass. It does no I/O.
package promptlayers

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"sigs.k8s.io/yaml"
)

// Use is what a prompt file is for.
type Use string

// The uses a prompt file can declare.
const (
	UseSystem Use = "system" // joins the agent's system prompt
	UseTurn   Use = "turn"   // the words of one turn the runtime builds, read by name
	UseTool   Use = "tool"   // words about a tool or its results, read by name
	UseSchema Use = "schema" // a JSON Schema for an answer format, read by name
)

// Reserved names are the keys of the policy ConfigMap that are not prompt files.
const (
	SystemKey = "system.txt"
	LayersKey = "layers.json"
)

const frontmatterFence = "---"

var fileNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

// ParseUse returns the Use named, system when it is empty, and an error for any other word.
func ParseUse(s string) (Use, error) {
	switch Use(s) {
	case "", UseSystem:
		return UseSystem, nil
	case UseTurn, UseTool, UseSchema:
		return Use(s), nil
	}
	return "", fmt.Errorf("use %q is not one of system, turn, tool, schema", s)
}

// ValidateFileName refuses a name that is not a plain file name: a path, a parent reference, a
// character a ConfigMap key cannot hold, or a key the operator writes itself.
func ValidateFileName(name string) error {
	if strings.Contains(name, "/") || strings.Contains(name, "..") {
		return fmt.Errorf("file %q must be a plain file name, with no slash and no parent reference", name)
	}
	if !fileNamePattern.MatchString(name) {
		return fmt.Errorf("file %q may hold only letters, digits, '.', '-' and '_', and starts with a letter or digit", name)
	}
	if name == SystemKey || name == LayersKey || name == "model-binding.json" {
		return fmt.Errorf("file %q is a key the operator writes itself", name)
	}
	return nil
}

// Meta is the frontmatter of a prompt file.
type Meta struct {
	Name         string   `json:"name,omitempty"`
	Description  string   `json:"description,omitempty"`
	Use          string   `json:"use,omitempty"`
	Placeholders []string `json:"placeholders,omitempty"`
	Marker       []string `json:"marker,omitempty"`
	Schema       string   `json:"schema,omitempty"`
	// Signals names the signals a behavior file of an archetype speaks of; the PromptModule webhook
	// refuses a name its archetype does not declare.
	Signals []string `json:"signals,omitempty"`
}

// UndeclaredSignals is the names in named that declared does not list, in the order named, each once. It is the
// one comparison of an archetype file's frontmatter signals with the signals its archetype declares: the
// PromptModule webhook and the archetype controllers both use it.
func UndeclaredSignals(named, declared []string) []string {
	var out []string
	for _, n := range named {
		if !slices.Contains(declared, n) && !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return out
}

// ParseFile splits a prompt file into its frontmatter and its body. A file that does not open
// with a frontmatter fence is all body. An opened fence that never closes, or frontmatter that
// is not valid, is an error: a half-read file must not reach a model.
func ParseFile(content string) (Meta, string, error) {
	var meta Meta
	rest, opened := strings.CutPrefix(content, frontmatterFence+"\n")
	if !opened {
		return meta, content, nil
	}
	head, body, closed := cutFence(rest)
	if !closed {
		return meta, "", fmt.Errorf("frontmatter opens with %s and never closes", frontmatterFence)
	}
	if err := yaml.UnmarshalStrict([]byte(head), &meta); err != nil {
		return meta, "", fmt.Errorf("frontmatter is not valid: %w", err)
	}
	if _, err := ParseUse(meta.Use); err != nil {
		return meta, "", err
	}
	return meta, strings.TrimPrefix(body, "\n"), nil
}

// cutFence splits text at the first line that is only the fence.
func cutFence(text string) (head, body string, found bool) {
	if strings.HasPrefix(text, frontmatterFence+"\n") {
		return "", text[len(frontmatterFence)+1:], true
	}
	if text == frontmatterFence {
		return "", "", true
	}
	if i := strings.Index(text, "\n"+frontmatterFence+"\n"); i >= 0 {
		return text[:i+1], text[i+len(frontmatterFence)+2:], true
	}
	if strings.HasSuffix(text, "\n"+frontmatterFence) {
		return text[:len(text)-len(frontmatterFence)], "", true
	}
	return "", "", false
}
