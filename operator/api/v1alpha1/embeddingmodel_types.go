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

// EmbeddingModelSpec defines the desired state of EmbeddingModel
type EmbeddingModelSpec struct {
	// ServerRef pins this embedding model to one ModelServer. Leave it out and
	// the operator binds the model to a ready ModelServer whose catalog lists it
	// with the embedding capability, so the crew names the model and the cluster
	// supplies the server. The bound server is in status.boundServer.
	// +optional
	ServerRef string `json:"serverRef,omitempty"`

	// Model is the embedding model name (e.g., nomic-embed-text, text-embedding-3-small)
	// +kubebuilder:validation:Required
	Model string `json:"model"`

	// Source is where the model's weights come from: an Ollama tag, or a Hugging Face
	// repository pinned to a commit. Declaring it lets the operator name exactly what
	// produced a RAGSource's vectors (status.identity), so an index is rebuilt when the
	// weights change under the same model name. Without it the identity is what the
	// server reports, and the embedding fingerprint still catches a change.
	// +optional
	Source *ModelSource `json:"source,omitempty"`

	// Dimensions is the vector dimension size produced by this model
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:default=768
	// +optional
	Dimensions int32 `json:"dimensions,omitempty"`

	// BatchSize is the maximum number of texts to embed in a single request
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:default=8
	// +optional
	BatchSize int32 `json:"batchSize,omitempty"`
}

// BoundServerName is the name of the ModelServer that serves the embedding model:
// spec.serverRef when set, otherwise the server the operator bound it to, or ""
// while none has the model.
func (e *EmbeddingModel) BoundServerName() string {
	if e.Spec.ServerRef != "" {
		return e.Spec.ServerRef
	}
	return e.Status.BoundServer
}

// EmbeddingModelInfo contains metadata about the embedding model
type EmbeddingModelInfo struct {
	// Dimensions is the actual vector dimension size
	Dimensions int32 `json:"dimensions,omitempty"`

	// MaxInputTokens is the maximum input size in tokens
	MaxInputTokens int32 `json:"maxInputTokens,omitempty"`

	// Family is the model family (e.g., nomic, openai, cohere)
	Family string `json:"family,omitempty"`
}

// ModelIdentity names what is serving an embedding model: where the weights come from and, where
// the server says, which exact weights they are. Two models with the same identity are the same
// weights; the fingerprint says whether they still behave the same.
type ModelIdentity struct {
	// SourceKind is where the weights come from: ollama or huggingFace.
	// +optional
	SourceKind string `json:"sourceKind,omitempty"`

	// Repo is the Hugging Face repository, or the Ollama tag.
	// +optional
	Repo string `json:"repo,omitempty"`

	// Revision is the Hugging Face commit the weights are pinned to.
	// +optional
	Revision string `json:"revision,omitempty"`

	// Digest is the checksum the server reports for the weights (Ollama's digest).
	// +optional
	Digest string `json:"digest,omitempty"`

	// Quantization is the quantization of the weights, as declared or as the server reports.
	// +optional
	Quantization string `json:"quantization,omitempty"`

	// Format is the file format of the weights the server reports (gguf).
	// +optional
	Format string `json:"format,omitempty"`
}

// EmbeddingFingerprint names a measurement of how a model embeds a fixed set of probe texts.
// The vectors themselves are in the fingerprint table of the namespace's schema in the vector
// store, under ID: the same weights give slightly different numbers on another accelerator, batch
// size or kernel, so a fingerprint is compared by cosine similarity, never by a hash.
type EmbeddingFingerprint struct {
	// ID names the measurement. A new measurement that is as similar to this one as the
	// tolerance asks keeps the ID; a model that embeds differently gets a new one.
	ID string `json:"id"`

	// ProbeSet is the version of the probe texts the measurement embedded. Measurements of
	// different probe sets are not compared.
	ProbeSet string `json:"probeSet"`
}

// EmbeddingModelStatus defines the observed state of EmbeddingModel
type EmbeddingModelStatus struct {
	// State is the current state (Pending, Pulling, Available, Error)
	State string `json:"state,omitempty"`

	// Ready indicates if the embedding model is ready for use
	Ready bool `json:"ready,omitempty"`

	// BoundServer is the ModelServer that serves this embedding model: spec.serverRef
	// when set, otherwise the server the operator bound it to. Empty while no
	// server has the model.
	// +optional
	BoundServer string `json:"boundServer,omitempty"`

	// Endpoint is the embedding API endpoint (from the server)
	// Used by RAGSource to configure the indexer
	Endpoint string `json:"endpoint,omitempty"`

	// Identity is what is serving the model now.
	// +optional
	Identity *ModelIdentity `json:"identity,omitempty"`

	// Fingerprint is the measurement of how the model embeds the probe set. It is made
	// when the model binds, when its server changes, and when its identity changes.
	// +optional
	Fingerprint *EmbeddingFingerprint `json:"fingerprint,omitempty"`

	// MeasuredFor is what the fingerprint was measured against (the server, its endpoint
	// and the identity), so a change of any of them measures again.
	// +optional
	MeasuredFor string `json:"measuredFor,omitempty"`

	// ModelInfo contains discovered model metadata
	// +optional
	ModelInfo *EmbeddingModelInfo `json:"modelInfo,omitempty"`

	// Pull is the download progress while the model is being pulled; it is
	// cleared once the model is on the server.
	// +optional
	Pull *PullProgress `json:"pull,omitempty"`

	// Message provides additional status information
	Message string `json:"message,omitempty"`

	// Conditions represent the latest available observations
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:shortName=emb
// +kubebuilder:printcolumn:name="Model",type=string,JSONPath=`.spec.model`
// +kubebuilder:printcolumn:name="Server",type=string,JSONPath=`.status.boundServer`
// +kubebuilder:printcolumn:name="Dimensions",type=integer,JSONPath=`.spec.dimensions`
// +kubebuilder:printcolumn:name="Ready",type=boolean,JSONPath=`.status.ready`
// +kubebuilder:printcolumn:name="State",type=string,JSONPath=`.status.state`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`

// EmbeddingModel is the Schema for the embeddingmodels API
type EmbeddingModel struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   EmbeddingModelSpec   `json:"spec,omitempty"`
	Status EmbeddingModelStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// EmbeddingModelList contains a list of EmbeddingModel
type EmbeddingModelList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []EmbeddingModel `json:"items"`
}

func init() {
	registerTypes(&EmbeddingModel{}, &EmbeddingModelList{})
}
