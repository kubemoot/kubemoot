/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package controller

import (
	"context"
	"fmt"
	"sort"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
)

// defaultQueryServicePort is the RAGSource query service port when spec.queryService.port is unset.
const defaultQueryServicePort int32 = 8000

// ragSourceEnvVars wires Agent.spec.ragSources into the runtime's kubemoot.rag-sources
// list, one indexed entry per reference, highest priority first and otherwise in the
// agent's order. A RAGSource whose query service is switched off has no endpoint to
// query and is left out.
func (r *AgentReconciler) ragSourceEnvVars(ctx context.Context, agent *kubemootv1alpha1.Agent) []corev1.EnvVar {
	targets := r.ragQueryTargets(ctx, agent)
	env := make([]corev1.EnvVar, 0, 4*len(targets))
	for i, t := range targets {
		env = append(env, ragSourceEnv(i, t.Ref, t.Endpoint, t.MCPEndpoint, t.Tool)...)
	}
	return env
}

// ragQueryTarget is one RAG source the agent queries and the endpoint it queries.
type ragQueryTarget struct {
	Ref      kubemootv1alpha1.RAGSourceRef
	Endpoint string
	// MCPEndpoint and Tool are where and through which tool the retrieval contract is called.
	MCPEndpoint string
	Tool        string
}

// ragQueryTargets is the one list of RAG query services an agent is configured with,
// highest priority first. The env (ragSourceEnvVars) and the egress rule
// (queryServiceEndpoints) both read it, so what the agent is told to call and what its
// egress allows cannot differ.
func (r *AgentReconciler) ragQueryTargets(ctx context.Context, agent *kubemootv1alpha1.Agent) []ragQueryTarget {
	var out []ragQueryTarget
	for _, ref := range byPriority(agent.Spec.RAGSources) {
		if endpoint, ok := r.ragQueryEndpointFor(ctx, ref.Name, agent.Namespace); ok {
			mcp, tool := r.ragContractFor(ctx, ref.Name, agent.Namespace, endpoint)
			out = append(out, ragQueryTarget{Ref: ref, Endpoint: endpoint, MCPEndpoint: mcp, Tool: tool})
		}
	}
	return out
}

// byPriority returns the references sorted by descending priority, keeping the
// declared order among equals.
func byPriority(refs []kubemootv1alpha1.RAGSourceRef) []kubemootv1alpha1.RAGSourceRef {
	sorted := append([]kubemootv1alpha1.RAGSourceRef(nil), refs...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Priority > sorted[j].Priority })
	return sorted
}

// ragSourceEnv renders one kubemoot.rag-sources[i] entry. SmallRye maps an indexed list
// from env only as KUBEMOOT_RAG_SOURCES_<i>__<FIELD>, with a double underscore after the
// index; the single-underscore form maps to nothing. TOP_K is emitted only when positive:
// the runtime skips a source whose topK is 0 and defaults an absent one. THRESHOLD is
// emitted only when set: the runtime sends the query service no floor for an absent one.
func ragSourceEnv(i int, ref kubemootv1alpha1.RAGSourceRef, endpoint, mcpEndpoint, tool string) []corev1.EnvVar {
	prefix := fmt.Sprintf("KUBEMOOT_RAG_SOURCES_%d__", i)
	env := []corev1.EnvVar{
		{Name: prefix + "NAME", Value: ref.Name},
		{Name: prefix + "ENDPOINT", Value: endpoint},
		// The retrieval contract: the runtime calls this MCP tool for the up-front search.
		{Name: prefix + "MCP_ENDPOINT", Value: mcpEndpoint},
		{Name: prefix + "TOOL", Value: tool},
	}
	if ref.TopK > 0 {
		env = append(env, corev1.EnvVar{Name: prefix + "TOP_K", Value: fmt.Sprintf("%d", ref.TopK)})
	}
	if ref.Threshold != "" {
		env = append(env, corev1.EnvVar{Name: prefix + "THRESHOLD", Value: ref.Threshold})
	}
	return env
}

// ragContractFor is the MCP endpoint and the tool the retrieval contract is called through for a RAGSource:
// an external engine's own, else the query service's /mcp and its <name>_search.
func (r *AgentReconciler) ragContractFor(ctx context.Context, name, namespace, endpoint string) (string, string) {
	ragSource := &kubemootv1alpha1.RAGSource{}
	if err := r.Get(ctx, types.NamespacedName{Name: name, Namespace: namespace}, ragSource); err == nil && isExternalEngine(ragSource) {
		return ragSource.Spec.Engine.External.URL, externalTool(ragSource)
	}
	return endpoint + ragSearchPath, name + searchToolSuffix
}

// ragQueryEndpointFor is the query endpoint the RAGSource reports, or the one its
// controller will create when the RAGSource is not yet reconciled or not yet applied;
// the RAGSource watch re-renders the agent when the reported endpoint differs. It
// reports false when the RAGSource's query service is switched off.
func (r *AgentReconciler) ragQueryEndpointFor(ctx context.Context, name, namespace string) (string, bool) {
	ragSource := &kubemootv1alpha1.RAGSource{}
	if err := r.Get(ctx, types.NamespacedName{Name: name, Namespace: namespace}, ragSource); err != nil {
		return ragQueryEndpoint(r.ConfigCache.GetQueryServiceEngine(), name, namespace, defaultQueryServicePort), true
	}
	if isExternalEngine(ragSource) {
		return ragSource.Spec.Engine.External.URL, true
	}
	if !queryServiceEnabled(ragSource) {
		return "", false
	}
	if ragSource.Status.QueryEndpoint != "" {
		return ragSource.Status.QueryEndpoint, true
	}
	return ragQueryEndpoint(r.ConfigCache.GetQueryServiceEngine(), name, namespace, queryServicePort(ragSource)), true
}

// queryServiceEnabled reports whether the RAGSource runs a query service; it does unless switched off.
func queryServiceEnabled(ragSource *kubemootv1alpha1.RAGSource) bool {
	if isExternalEngine(ragSource) {
		return false
	}
	qs := ragSource.Spec.QueryService
	return qs == nil || kubemootv1alpha1.BoolOrTrue(qs.Enabled)
}

// queryServicePort is the RAGSource's query service port, or the default.
func queryServicePort(ragSource *kubemootv1alpha1.RAGSource) int32 {
	if ragSource.Spec.QueryService != nil && ragSource.Spec.QueryService.Port > 0 {
		return ragSource.Spec.QueryService.Port
	}
	return defaultQueryServicePort
}
