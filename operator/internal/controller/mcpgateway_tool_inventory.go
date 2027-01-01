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
	"encoding/json"
	"fmt"
	"net/http"
	"sort"

	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// gatewayToolList is the body of the Kubemoot gateway's GET /admin/tools: every tool with the
// registered name of the server that offers it.
type gatewayToolList struct {
	Tools []struct {
		Name       string `json:"name"`
		ServerName string `json:"serverName"`
	} `json:"tools"`
}

// toolNamesByServer groups the gateway's tools by the server that offers them, each list sorted.
func toolNamesByServer(list gatewayToolList) map[string][]string {
	out := map[string][]string{}
	for _, t := range list.Tools {
		out[t.ServerName] = append(out[t.ServerName], t.Name)
	}
	for _, names := range out {
		sort.Strings(names)
	}
	return out
}

// mcpTools turns tool names into the status list.
func mcpTools(names []string) []kubemootv1alpha1.MCPTool {
	if len(names) == 0 {
		return nil
	}
	tools := make([]kubemootv1alpha1.MCPTool, 0, len(names))
	for _, n := range names {
		tools = append(tools, kubemootv1alpha1.MCPTool{Name: n})
	}
	return tools
}

// syncToolInventory records on each registered MCPServer the tool names the gateway lists for it
// (status.tools), so an Agent can tell which servers offer a tool. A gateway that cannot be read
// leaves the lists as they were; the next reconcile tries again.
func (r *MCPGatewayReconciler) syncToolInventory(ctx context.Context, gateway *kubemootv1alpha1.MCPGateway,
	mcpServers []kubemootv1alpha1.MCPServer, registered map[string]string) {
	if gateway.Spec.Implementation != "" && gateway.Spec.Implementation != kubemootv1alpha1.ImplementationKubemoot {
		return
	}
	log := logf.FromContext(ctx)
	list, err := r.fetchGatewayTools(ctx, gateway)
	if err != nil {
		log.V(1).Info("Not recording the gateway's tools on its MCPServers", "error", err.Error())
		return
	}
	byServer := toolNamesByServer(list)
	for i := range mcpServers {
		server := &mcpServers[i]
		if _, ok := registered[server.Name]; !ok {
			continue
		}
		want := mcpTools(byServer[server.Name])
		if sameToolNames(server.Status.Tools, want) {
			continue
		}
		patch := client.MergeFrom(server.DeepCopy())
		server.Status.Tools = want
		if err := r.Status().Patch(ctx, server, patch); err != nil {
			log.V(1).Info("Recording an MCPServer's tools failed", "mcpServer", server.Name, "error", err.Error())
		}
	}
}

// fetchGatewayTools reads the gateway's tool list with the admin token.
func (r *MCPGatewayReconciler) fetchGatewayTools(ctx context.Context, gateway *kubemootv1alpha1.MCPGateway) (gatewayToolList, error) {
	var list gatewayToolList
	resp, err := r.adminGet(ctx, gateway, "/admin/tools")
	if err != nil {
		return list, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return list, fmt.Errorf(gatewayAnswered, resp.Status)
	}
	return list, json.NewDecoder(resp.Body).Decode(&list)
}

// gatewayAnswered is the error of an admin request the gateway did not answer with success.
const gatewayAnswered = "the gateway answered %s"

// adminGet reads a route of the gateway's admin port with the admin token. The caller closes the body.
func (r *MCPGatewayReconciler) adminGet(ctx context.Context, gateway *kubemootv1alpha1.MCPGateway,
	path string) (*http.Response, error) {
	token, err := r.getAdminAPIToken(ctx, gateway)
	if err != nil {
		return nil, err
	}
	url := fmt.Sprintf("http://%s.%s.svc:%d%s", gateway.Name, gateway.Namespace, gatewayAdminPort(gateway), path)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	if token != "" {
		req.Header.Set("Authorization", bearerPrefix+token)
	}
	return r.httpClientOrDefault().Do(req)
}
