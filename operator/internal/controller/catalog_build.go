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

// catalog_build.go works out which weights each served model is (its build), so
// evidence about a model can be kept by build and not by the server or the
// accelerator that serves it now. The build comes from what the engine reports
// (an Ollama tag and digest, the repository a vLLM server says it loaded) and what
// is declared (the kubemoot-vllm chart's annotation, a Model's huggingFace source).
package controller

import (
	"strings"

	aiv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	ollamaengine "github.com/kubemoot/kubemoot/operator/internal/engine/ollama"
)

// buildID is the stable key of a build; empty for a build that names nothing.
func buildID(b *aiv1alpha1.ModelBuild) string {
	switch {
	case b.Tag != "":
		return "ollama:" + b.Tag + "@" + b.Digest
	case b.Repo != "":
		id := "hf:" + b.Repo + "@" + b.Revision
		if b.Quantization != "" {
			id += "#" + b.Quantization
		}
		return id
	}
	return ""
}

// finishBuild sets the ID of b; a build that names nothing is nil.
func finishBuild(b *aiv1alpha1.ModelBuild) *aiv1alpha1.ModelBuild {
	if b == nil {
		return nil
	}
	if b.ID = buildID(b); b.ID == "" {
		return nil
	}
	return b
}

// looksLikeRepo reports whether a path a server says it loaded from is a repository
// (owner/name), not a local directory, which names no build.
func looksLikeRepo(root string) bool {
	owner, name, ok := strings.Cut(root, "/")
	return ok && owner != "" && name != "" && !strings.ContainsAny(root, " \\") &&
		!strings.HasPrefix(root, "/") && !strings.HasPrefix(root, ".") && !strings.Contains(name, "/")
}

// vllmBuild is the build of a vLLM served model from its declaration (the chart's
// annotation) and the repository its server reports. The server cannot report the
// revision, so the revision and quantization come from the declaration, and only
// while the declared repository is the one the server reports: a server that loaded
// another repository is not running what was declared, so the reported repository
// stands alone (the Model's ServedRepoMatches condition reports the difference).
func vllmBuild(d declaredModel, servedRoot string) *aiv1alpha1.ModelBuild {
	b := &aiv1alpha1.ModelBuild{Repo: d.Repo, Revision: d.Revision, Quantization: d.Quantization}
	if looksLikeRepo(servedRoot) {
		if b.Repo != "" && !strings.EqualFold(b.Repo, servedRoot) {
			b = &aiv1alpha1.ModelBuild{}
		}
		b.Repo = servedRoot
	}
	return finishBuild(b)
}

// ollamaBuild is the build of an Ollama model: its tag and the digest the engine
// reports (empty when it reports none), and the quantization level it reports.
func ollamaBuild(t ollamaengine.ModelInfo) *aiv1alpha1.ModelBuild {
	if t.Name == "" {
		return nil
	}
	return finishBuild(&aiv1alpha1.ModelBuild{Tag: t.Name, Digest: t.Digest, Quantization: t.Details.QuantizationLevel})
}

// overlayBuild applies a Model's huggingFace source to a build. The Model fills what
// the build lacks (all of it when the engine reported nothing) and never overrides a
// repository the server reported: weights that differ from the declaration are
// reported as they are.
func overlayBuild(b *aiv1alpha1.ModelBuild, m *aiv1alpha1.Model) *aiv1alpha1.ModelBuild {
	src := m.Spec.Source
	if src == nil || src.HuggingFace == nil {
		return b
	}
	hf := src.HuggingFace
	switch {
	case b == nil:
		return finishBuild(&aiv1alpha1.ModelBuild{Repo: hf.Repo, Revision: hf.Revision, Quantization: hf.Quantization})
	case b.Repo == "" || !strings.EqualFold(b.Repo, hf.Repo):
		return b
	}
	out := *b
	if out.Revision == "" {
		out.Revision = hf.Revision
	}
	if out.Quantization == "" {
		out.Quantization = hf.Quantization
	}
	return finishBuild(&out)
}
