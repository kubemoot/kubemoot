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
	"regexp"
	"strings"

	aiv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	ollamaengine "github.com/kubemoot/kubemoot/operator/internal/engine/ollama"
	"github.com/kubemoot/kubemoot/operator/internal/engine/vllm"
)

// buildID is the stable key of a build; empty for a build that names nothing. The key
// is normalized (repository and quantization lower-cased, quantization trimmed) so the
// same weights get one id whether the repository came from the server or the
// declaration and however the quantization was written; the build's own fields keep
// what was declared or reported, for display.
func buildID(b *aiv1alpha1.ModelBuild) string {
	switch {
	case b.Tag != "":
		return "ollama:" + b.Tag + "@" + b.Digest
	case b.Repo != "":
		id := "hf:" + strings.ToLower(b.Repo) + "@" + b.Revision
		if q := aiv1alpha1.QuantizationKey(b.Quantization); q != "" {
			id += "#" + q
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

// repoPattern is a Hugging Face repository name: owner/name, each part of letters,
// digits, dots, underscores and hyphens, starting with a letter or digit.
var repoPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*/[A-Za-z0-9][A-Za-z0-9._-]*$`)

// looksLikeRepo reports whether a path a server says it loaded from is a repository
// (owner/name), not a local path (absolute, relative with dots, trailing slash or
// more segments), which names no build. A relative directory shaped exactly like
// owner/name cannot be told from a repository; a declaration for the model resolves
// it, because a root that differs from the declared repository is reported as it is.
func looksLikeRepo(root string) bool {
	return repoPattern.MatchString(root)
}

// servedIndex is what a server's /v1/models says, by served name; a name listed twice
// keeps its first entry. A name not listed has the zero entry.
func servedIndex(served []vllm.ServedModel) map[string]vllm.ServedModel {
	out := make(map[string]vllm.ServedModel, len(served))
	for _, m := range served {
		if _, ok := out[m.ID]; !ok {
			out[m.ID] = m
		}
	}
	return out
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
		return finishBuild(&aiv1alpha1.ModelBuild{Repo: hf.Repo, Revision: hf.Revision, Quantization: declaredQuantization(m)})
	case b.Repo == "" || !strings.EqualFold(b.Repo, hf.Repo):
		return b
	}
	out := *b
	if out.Revision == "" {
		out.Revision = hf.Revision
	}
	if out.Quantization == "" {
		out.Quantization = declaredQuantization(m)
	}
	return finishBuild(&out)
}

// declaredQuantization is the quantization text a Model's declaration gives its
// build: the source's free text, else the structured quantizationScheme written back
// as the text it parses from (aiv1alpha1.QuantizationScheme.String). Free text keeps
// its own normalized form as the key, so existing build ids do not change.
func declaredQuantization(m *aiv1alpha1.Model) string {
	if hf := m.Spec.Source.HuggingFace; hf.Quantization != "" {
		return hf.Quantization
	}
	if q := m.Spec.QuantizationScheme; q != nil {
		return q.String()
	}
	return ""
}
