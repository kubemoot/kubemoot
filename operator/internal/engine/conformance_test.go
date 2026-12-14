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

package engine_test

import (
	"testing"

	aiv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/internal/engine/enginetest"
	"github.com/kubemoot/kubemoot/operator/internal/engine/ollama"
	"github.com/kubemoot/kubemoot/operator/internal/engine/vllm"
)

// TestAdaptersConform is the adapter conformance suite. Adding a model server
// type means adding one row here and passing it; see docs/architecture/model-server-adapters.md.
func TestAdaptersConform(t *testing.T) {
	enginetest.Run(t, []enginetest.Case{vllmCase(), ollamaCase(), opaqueCase()})
}

func vllmCase() enginetest.Case {
	return enginetest.Case{
		Name:          "vllm",
		Profile:       enginetest.ProfileVLLM,
		Factory:       vllm.Factory,
		ProbePath:     "/health",
		RequestCounts: true,
		Lifecycle:     true,
		Spec: func(endpoint string, models []string) aiv1alpha1.ModelServerSpec {
			spec := aiv1alpha1.ModelServerSpec{Type: aiv1alpha1.ServerTypeVLLM}
			for _, m := range models {
				spec.Servers = append(spec.Servers, aiv1alpha1.VLLMServer{Model: m, Endpoint: endpoint})
			}
			return spec
		},
	}
}

func ollamaCase() enginetest.Case {
	return enginetest.Case{
		Name:      "ollama",
		Profile:   enginetest.ProfileOllama,
		Factory:   ollama.Factory,
		ProbePath: "/api/ps",
		Lifecycle: true,
		Spec:      endpointSpec(aiv1alpha1.ServerTypeOllama),
	}
}

func opaqueCase() enginetest.Case {
	return enginetest.Case{
		Name:      "opaque OpenAI-compatible",
		Profile:   enginetest.ProfileOpaque,
		Factory:   enginetest.NewOpaque,
		ProbePath: "/v1/models",
		Spec:      endpointSpec(""),
	}
}

// endpointSpec points a server of one type at its endpoint.
func endpointSpec(t aiv1alpha1.ServerType) func(string, []string) aiv1alpha1.ModelServerSpec {
	return func(endpoint string, _ []string) aiv1alpha1.ModelServerSpec {
		return aiv1alpha1.ModelServerSpec{Type: t, Endpoint: endpoint}
	}
}
