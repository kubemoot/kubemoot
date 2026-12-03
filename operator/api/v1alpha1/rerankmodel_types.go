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

package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// RerankProtocol is the HTTP interface a model server answers a rerank request in.
// +kubebuilder:validation:Enum=vllm;tei
type RerankProtocol string

const (
	// RerankProtocolVLLM is the Jina and Cohere compatible rerank API of vLLM:
	// POST /v1/rerank with {model, query, documents}, answered with
	// {results: [{index, relevance_score}]}.
	RerankProtocolVLLM RerankProtocol = "vllm"
	// RerankProtocolTEI is the rerank route of Hugging Face Text Embeddings Inference:
	// POST /rerank with {query, texts}, answered with [{index, score}].
	RerankProtocolTEI RerankProtocol = "tei"
)

// RerankModelSpec defines the desired state of RerankModel
type RerankModelSpec struct {
	// ServerRef pins this reranker to one ModelServer. Leave it out and the operator binds
	// the model to a ready vLLM ModelServer that serves it.
	// +optional
	ServerRef string `json:"serverRef,omitempty"`

	// Model is the reranker's name on the server (for example BAAI/bge-reranker-v2-m3).
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:MinLength=1
	Model string `json:"model"`

	// Source is where the model's weights come from, as for an EmbeddingModel. Declaring it
	// puts the exact weights in status.identity.
	// +optional
	Source *ModelSource `json:"source,omitempty"`

	// Protocol is the rerank interface the server answers in. The default follows the server:
	// vllm for a vLLM ModelServer, tei otherwise.
	// +optional
	Protocol RerankProtocol `json:"protocol,omitempty"`
}

// RerankModelStatus defines the observed state of RerankModel
type RerankModelStatus struct {
	// State is the current state (Pending, Available, Error)
	State string `json:"state,omitempty"`

	// Ready indicates if the reranker can be used
	Ready bool `json:"ready,omitempty"`

	// BoundServer is the ModelServer that serves this reranker.
	// +optional
	BoundServer string `json:"boundServer,omitempty"`

	// Endpoint is the server's base URL for this model.
	// +optional
	Endpoint string `json:"endpoint,omitempty"`

	// Protocol is the rerank interface the query service speaks to the endpoint.
	// +optional
	Protocol RerankProtocol `json:"protocol,omitempty"`

	// Identity is what is serving the model now. Reranking leaves no vectors behind, so a
	// reranker has no fingerprint and a change of it rebuilds no index.
	// +optional
	Identity *ModelIdentity `json:"identity,omitempty"`

	// Message provides additional status information
	Message string `json:"message,omitempty"`

	// Conditions represent the latest available observations
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// BoundServerName is the ModelServer that serves the reranker: spec.serverRef when set,
// otherwise the server the operator bound it to, or "" while none has the model.
func (r *RerankModel) BoundServerName() string {
	if r.Spec.ServerRef != "" {
		return r.Spec.ServerRef
	}
	return r.Status.BoundServer
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:shortName=rrk
// +kubebuilder:printcolumn:name="Model",type=string,JSONPath=`.spec.model`
// +kubebuilder:printcolumn:name="Server",type=string,JSONPath=`.status.boundServer`
// +kubebuilder:printcolumn:name="Ready",type=boolean,JSONPath=`.status.ready`
// +kubebuilder:printcolumn:name="State",type=string,JSONPath=`.status.state`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`

// RerankModel is the Schema for the rerankmodels API: a cross-encoder a RAGSource may rerank its
// candidates with. Like an EmbeddingModel it is served through a ModelServer.
type RerankModel struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   RerankModelSpec   `json:"spec,omitempty"`
	Status RerankModelStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// RerankModelList contains a list of RerankModel
type RerankModelList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []RerankModel `json:"items"`
}

func init() {
	registerTypes(&RerankModel{}, &RerankModelList{})
}
