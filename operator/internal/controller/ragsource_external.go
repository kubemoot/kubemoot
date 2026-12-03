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

// ragsource_external.go serves a RAGSource from a retrieval engine outside Kubemoot. The operator
// does not index, embed or run a query service for it: it checks that the engine's MCP endpoint lists the
// search tool and answers one probe query with structured passages (the retrieval contract), then
// reports the endpoint. The embedding rules do not apply to it, because the engine owns its embeddings;
// the status message says so.
package controller

import (
	"context"
	"fmt"
	"time"

	ctrl "sigs.k8s.io/controller-runtime"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

const (
	// searchToolSuffix makes the contract's tool name from a source's name: <source>_search.
	searchToolSuffix = "_search"
	// externalRecheck is the safety net for an external engine that is ready: a change of the RAGSource
	// wakes the reconcile at once, and nothing else of the engine's is watched.
	externalRecheck = 5 * time.Minute
	// externalRetry is how soon an engine that failed its check is checked again.
	externalRetry = 60 * time.Second
)

// ExternalEngineChecker checks that an external engine meets the retrieval contract well enough to serve.
type ExternalEngineChecker interface {
	Check(ctx context.Context, url, tool string) error
}

// isExternalEngine reports whether the RAGSource is served by an engine outside Kubemoot.
func isExternalEngine(rs *kubemootv1alpha1.RAGSource) bool {
	return rs.Spec.Engine != nil && rs.Spec.Engine.External != nil
}

// externalTool is the external engine's search tool: the declared name, else <source>_search.
func externalTool(rs *kubemootv1alpha1.RAGSource) string {
	if t := rs.Spec.Engine.External.Tool; t != "" {
		return t
	}
	return rs.Name + searchToolSuffix
}

// reconcileExternal checks the external engine and reports its endpoint.
func (r *RAGSourceReconciler) reconcileExternal(ctx context.Context, rs *kubemootv1alpha1.RAGSource) (ctrl.Result, error) {
	ext := rs.Spec.Engine.External
	tool := externalTool(rs)
	if err := r.reconcileSearchTool(ctx, rs); err != nil {
		return ctrl.Result{}, err
	}
	if r.ExternalEngines == nil {
		rs.Status.QueryEndpoint = ""
		return r.updateStatus(ctx, rs, "Pending", false, "The operator has no way to check an external engine")
	}
	if err := r.ExternalEngines.Check(ctx, ext.URL, tool); err != nil {
		rs.Status.QueryEndpoint = ""
		res, err := r.updateStatus(ctx, rs, "Pending", false,
			fmt.Sprintf("The external engine at %s does not meet the retrieval contract: %v", ext.URL, err))
		res.RequeueAfter = externalRetry
		return res, err
	}
	rs.Status.QueryEndpoint = ext.URL
	res, err := r.updateStatus(ctx, rs, phaseReady, true, fmt.Sprintf(
		"Served by the external engine at %s through the tool %s. Kubemoot does not index or embed for it; "+
			"the engine owns its embeddings, so the embedding model and fingerprint rules do not apply", ext.URL, tool))
	res.RequeueAfter = externalRecheck
	return res, err
}
