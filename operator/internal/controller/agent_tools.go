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
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/predicate"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

const (
	// ConditionToolsResolved is the Agent condition that reports an enabledTools entry the agent
	// cannot be given because it names no server and two or more MCPServers offer the tool. It is
	// present only while there is such an entry: the agent is not offered the tool, and nothing is
	// called, until the entry is written <server>/<tool>.
	ConditionToolsResolved = "ToolsResolved"

	reasonAmbiguousTool = "AmbiguousTool"

	// toolServerSeparator joins the MCPServer and the tool in an enabledTools or disabledTools entry.
	toolServerSeparator = "/"
)

// splitToolEntry separates an enabledTools entry into its server and tool; the server is empty for
// a bare tool name.
func splitToolEntry(entry string) (server, tool string) {
	if i := strings.Index(entry, toolServerSeparator); i > 0 && i < len(entry)-1 {
		return entry[:i], entry[i+1:]
	}
	return "", entry
}

// toolInventory maps each tool name to the sorted names of the ready MCPServers that offer it, as
// the gateway reported them in status.tools.
func toolInventory(servers []kubemootv1alpha1.MCPServer) map[string][]string {
	byTool := map[string][]string{}
	for i := range servers {
		s := &servers[i]
		if !s.Status.Ready {
			continue
		}
		for _, t := range s.Status.Tools {
			byTool[t.Name] = append(byTool[t.Name], s.Name)
		}
	}
	for _, names := range byTool {
		sort.Strings(names)
	}
	return byTool
}

// ambiguousToolEntries are the bare enabledTools entries that two or more servers offer, with those
// servers. An entry that names its server is never ambiguous.
func ambiguousToolEntries(enabled []string, inventory map[string][]string) map[string][]string {
	out := map[string][]string{}
	for _, entry := range enabled {
		if server, tool := splitToolEntry(entry); server == "" && len(inventory[tool]) > 1 {
			out[tool] = inventory[tool]
		}
	}
	return out
}

// toolsResolvedCondition reports the ambiguous entries, or nil when there are none.
func toolsResolvedCondition(agent *kubemootv1alpha1.Agent, ambiguous map[string][]string) *metav1.Condition {
	if len(ambiguous) == 0 {
		return nil
	}
	entries := make([]string, 0, len(ambiguous))
	for entry := range ambiguous {
		entries = append(entries, entry)
	}
	sort.Strings(entries)
	parts := make([]string, 0, len(entries))
	for _, entry := range entries {
		parts = append(parts, fmt.Sprintf("%s (offered by %s, write it as <server>/%s)",
			entry, strings.Join(ambiguous[entry], " and "), entry))
	}
	return &metav1.Condition{
		Type: ConditionToolsResolved, Status: metav1.ConditionFalse, Reason: reasonAmbiguousTool,
		ObservedGeneration: agent.Generation,
		Message: "enabledTools names " + strings.Join(parts, "; ") +
			", so the agent is not given it and no call is made until a server is named",
	}
}

// syncToolsResolved records the ToolsResolved condition and writes the status when it changed.
func (r *AgentReconciler) syncToolsResolved(ctx context.Context, agent *kubemootv1alpha1.Agent) error {
	var ambiguous map[string][]string
	if len(agent.Spec.EnabledTools) > 0 {
		servers := &kubemootv1alpha1.MCPServerList{}
		if err := r.List(ctx, servers, client.InNamespace(agent.Namespace)); err != nil {
			return fmt.Errorf("listing MCPServers for the tool check: %w", err)
		}
		ambiguous = ambiguousToolEntries(agent.Spec.EnabledTools, toolInventory(servers.Items))
	}
	var changed bool
	if cond := toolsResolvedCondition(agent, ambiguous); cond != nil {
		changed = meta.SetStatusCondition(&agent.Status.Conditions, *cond)
	} else {
		changed = meta.RemoveStatusCondition(&agent.Status.Conditions, ConditionToolsResolved)
	}
	if !changed {
		return nil
	}
	if err := r.Status().Update(ctx, agent); err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("recording the tool check in the status: %w", err)
	}
	return nil
}

// serverToolsChanged passes an MCPServer whose reported tools or readiness changed, the inputs of
// the ToolsResolved condition.
func serverToolsChanged() predicate.Predicate {
	return predicate.Funcs{UpdateFunc: func(e event.UpdateEvent) bool {
		oldServer, ok1 := e.ObjectOld.(*kubemootv1alpha1.MCPServer)
		newServer, ok2 := e.ObjectNew.(*kubemootv1alpha1.MCPServer)
		return !ok1 || !ok2 || oldServer.Status.Ready != newServer.Status.Ready ||
			!sameToolNames(oldServer.Status.Tools, newServer.Status.Tools)
	}}
}

// sameToolNames reports whether two tool lists name the same tools in the same order.
func sameToolNames(a, b []kubemootv1alpha1.MCPTool) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Name != b[i].Name {
			return false
		}
	}
	return true
}
