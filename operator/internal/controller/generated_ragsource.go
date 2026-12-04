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

package controller

import (
	"context"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/tools/events"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// A RAGSource the operator makes for itself (the tool index of an MCPServer or of an MCPGateway,
// the resume index of a crew) is reconciled to the spec its generator wants on every reconcile,
// never created once and left: a generator that only creates leaves the object with whatever
// the installation said the day it was made, for example an embedding model that has since
// changed. The generator owns the fields it sets, which are the ones the apply functions below
// write; every other field of the spec belongs to the RAGSource controller, the defaulting
// of the API server or a person, and is left as it is.

// The component labels of the RAGSources the operator generates, written when it makes one and read
// when it decides whether an object is one of its own.
const (
	componentToolIndex    = "tool-index"     // the tool index of an MCPServer
	componentMCPToolIndex = "mcp-tool-index" // the tool index of an MCPGateway
	componentResumeRAG    = "resume-rag"     // the resume index of a crew
)

// reasonRAGSourceRejected is the event reason on an owner whose generated RAGSource the API server refused.
const reasonRAGSourceRejected = "RAGSourceRejected"

// reasonRAGSourceNotGenerated is the event reason on an owner whose same-named RAGSource is not its own.
const reasonRAGSourceNotGenerated = "RAGSourceNotGenerated"

// isGeneratedRAGSource reports whether the operator made the RAGSource for a generator: it is
// controlled by the owner, or it carries the operator's managed-by label and a generated component.
// A RAGSource a person made under the same name is neither, and is never written.
func isGeneratedRAGSource(owner client.Object, rs *kubemootv1alpha1.RAGSource) bool {
	if metav1.IsControlledBy(rs, owner) {
		return true
	}
	return hasGeneratedRAGSourceLabels(&rs.ObjectMeta)
}

// hasGeneratedRAGSourceLabels reports whether an object carries the labels the operator puts on a
// RAGSource it generates: its managed-by value and one of the generated components. A RAGSource the
// operator manages for another reason has neither of those components.
func hasGeneratedRAGSourceLabels(meta *metav1.ObjectMeta) bool {
	switch meta.Labels[labelComponent] {
	case componentToolIndex, componentMCPToolIndex, componentResumeRAG:
		return meta.Labels[labelManagedBy] == managedByValue
	}
	return false
}

// patchGeneratedRAGSource applies the generator's fields to an existing RAGSource of the operator's
// own making and patches only that change. It writes nothing, and reports false, when the object
// already has them. A same-named RAGSource the operator did not make is left alone: the conflict is
// logged and put on the owner as a Warning event (rec may be nil), and that is not an error, so
// the owner is not retried for it.
func patchGeneratedRAGSource(ctx context.Context, c client.Client, rec events.EventRecorder, owner client.Object,
	rs *kubemootv1alpha1.RAGSource, apply func(*kubemootv1alpha1.RAGSourceSpec)) (bool, error) {
	if !isGeneratedRAGSource(owner, rs) {
		logf.FromContext(ctx).Info("Not updating a RAGSource the operator did not generate", "ragSource", rs.Name, "owner", owner.GetName())
		if rec != nil {
			rec.Eventf(owner, rs, corev1.EventTypeWarning, reasonRAGSourceNotGenerated, "Reconcile",
				"RAGSource %s has the name the operator uses for %s's generated RAGSource but was not made by it, so it is left as it is; rename or delete it to have the operator manage it", rs.Name, owner.GetName())
		}
		return false, nil
	}
	before := rs.DeepCopy()
	apply(&rs.Spec)
	if equality.Semantic.DeepEqual(before.Spec, rs.Spec) {
		return false, nil
	}
	err := c.Patch(ctx, rs, client.MergeFrom(before))
	reportRejected(rec, owner, rs, err)
	return true, err
}

// reportRejected puts a Warning on the owner when the API server refuses a generated RAGSource as invalid.
// After an upgrade that is a CRD the cluster has not updated: the chart's crds/ directory is installed
// once and a plain helm upgrade leaves it as it was, so a new source type or field is refused until the
// CRDs are applied. The error is returned and retried; the event says what to do.
func reportRejected(rec events.EventRecorder, owner client.Object, rs *kubemootv1alpha1.RAGSource, err error) {
	if err == nil || rec == nil || !apierrors.IsInvalid(err) {
		return
	}
	rec.Eventf(owner, rs, corev1.EventTypeWarning, reasonRAGSourceRejected, "Reconcile",
		"the API server refused the generated RAGSource %s: %v; after an upgrade, apply the CRDs of the chart (helm show crds | kubectl apply --server-side --force-conflicts -f -), which helm upgrade does not update", rs.Name, err)
}

// deleteGeneratedRAGSource deletes a RAGSource the owner generated, with its Jobs and pods (they belong to
// it by owner reference). Only an object the owner controls is deleted: the labels alone are not enough,
// because a person can copy them. It reports whether it deleted one.
func deleteGeneratedRAGSource(ctx context.Context, c client.Client, owner client.Object, rs *kubemootv1alpha1.RAGSource) bool {
	if !metav1.IsControlledBy(rs, owner) || !rs.DeletionTimestamp.IsZero() {
		return false
	}
	policy := metav1.DeletePropagationBackground
	if err := c.Delete(ctx, rs, &client.DeleteOptions{PropagationPolicy: &policy}); err != nil && !apierrors.IsNotFound(err) {
		logf.FromContext(ctx).Error(err, "Failed to remove a generated RAGSource", "ragSource", rs.Name, "owner", owner.GetName())
		return false
	}
	logf.FromContext(ctx).Info("Removed a generated RAGSource its owner no longer wants", "ragSource", rs.Name, "owner", owner.GetName())
	return true
}

// applyEmbeddingModel is the generator's embedding model: the name of the installation's
// default EmbeddingModel, or the one the generator's owner names.
func applyEmbeddingModel(spec *kubemootv1alpha1.RAGSourceSpec, ref string) {
	spec.EmbeddingModelRef = ref
}

// applyMCPRegistrySource sets the registry source a tool index reads: its type, URL, kind, filter and
// credential. Other fields of the registry source are left.
func applyMCPRegistrySource(spec *kubemootv1alpha1.RAGSourceSpec, want *kubemootv1alpha1.RAGMCPRegistrySource) {
	if want == nil {
		return
	}
	spec.Source.Type = kubemootv1alpha1.RAGSourceTypeMCPRegistry
	if spec.Source.MCPRegistry == nil {
		spec.Source.MCPRegistry = &kubemootv1alpha1.RAGMCPRegistrySource{}
	}
	got := spec.Source.MCPRegistry
	got.URL, got.Type, got.AuthSecretRef, got.Filter = want.URL, want.Type, want.AuthSecretRef, want.Filter
}

// applyMCPServerSource sets the MCP server source a tool index reads, and clears the registry source an
// earlier release made the index with: a tool server is not a registry.
func applyMCPServerSource(spec *kubemootv1alpha1.RAGSourceSpec, want *kubemootv1alpha1.RAGMCPServerSource) {
	if want == nil {
		return
	}
	spec.Source.Type = kubemootv1alpha1.RAGSourceTypeMCPServer
	spec.Source.MCPRegistry = nil
	if spec.Source.MCPServer == nil {
		spec.Source.MCPServer = &kubemootv1alpha1.RAGMCPServerSource{}
	}
	got := spec.Source.MCPServer
	got.URL, got.Transport, got.Name = want.URL, want.Transport, want.Name
	got.AuthSecretRef, got.AuthHeader = want.AuthSecretRef, want.AuthHeader
}

// applyNatsKVSource sets the NATS key-value source of a resume index: bucket, key and content hash.
func applyNatsKVSource(spec *kubemootv1alpha1.RAGSourceSpec, want *kubemootv1alpha1.NatsKVSource) {
	if want == nil {
		return
	}
	spec.Source.Type = kubemootv1alpha1.RAGSourceTypeNatsKV
	if spec.Source.NatsKV == nil {
		spec.Source.NatsKV = &kubemootv1alpha1.NatsKVSource{}
	}
	got := spec.Source.NatsKV
	got.Bucket, got.Key, got.ContentHash = want.Bucket, want.Key, want.ContentHash
}

// applyChunkSizes sets the chunk size and overlap, leaving the other chunking fields.
func applyChunkSizes(spec *kubemootv1alpha1.RAGSourceSpec, want *kubemootv1alpha1.ChunkingConfig) {
	if want == nil {
		return
	}
	if spec.Chunking == nil {
		spec.Chunking = &kubemootv1alpha1.ChunkingConfig{}
	}
	spec.Chunking.ChunkSize, spec.Chunking.ChunkOverlap = want.ChunkSize, want.ChunkOverlap
}
