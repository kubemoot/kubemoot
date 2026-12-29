/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

// gateway_authz_input.go derives what the tool gateway seam needs from the live resources: the
// MCP servers a gateway fronts and the callers (each agent's ServiceAccount) with the tools each
// may call. It reads the Agents, the Crew and the ServiceAccounts of the gateway's namespace on
// every reconcile, so the same state always gives the same input and a removed agent, account or
// server is gone from the next one.
package controller

import (
	"context"
	"net/url"
	"sort"
	"strconv"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/internal/gateway"
	"github.com/kubemoot/kubemoot/operator/pkg/toolentry"
)

const (
	// defaultAgentAccount is the account an agent in no crew, naming none, runs as. It is never
	// admitted: every pod of the namespace that names no account shares it, so it says nothing
	// about which agent is calling.
	defaultAgentAccount = "default"

	streamablePath = "/mcp"
	// metaToolSearch and metaToolLoad are the names of the gateway's own tools (MetaToolsService.java).
	metaToolSearch = "search_tools"
	metaToolLoad   = "load_tools"
	ssePath        = "/sse"
	// noCrewFolder is the runtime's crew segment for an agent in no crew (CrewScope.ARTIFACT_NO_CREW).
	noCrewFolder = "nocrew"
	schemeHTTPS  = "https"
)

// buildAuthzInput is everything the seam renders for one gateway.
func (r *MCPGatewayReconciler) buildAuthzInput(ctx context.Context, gw *kubemootv1alpha1.MCPGateway,
	servers []kubemootv1alpha1.MCPServer) (gateway.Input, error) {
	fronted := authzServers(servers)
	callers, err := r.authzCallers(ctx, gw.Namespace, servers, fronted)
	if err != nil {
		return gateway.Input{}, err
	}
	port := gw.Spec.Port
	if port == 0 {
		port = defaultGatewayPort
	}
	return gateway.Input{
		Name: gw.Name, Namespace: gw.Namespace, Port: port, Issuer: r.ToolAuthz.Issuer,
		Backend: gatewayBackend(gw), Servers: fronted, Callers: callers, MetaTools: metaToolNames(gw),
	}, nil
}

// gatewayBackend is where the product sends every call: the Kubemoot gateway's tool port, over
// Streamable HTTP (the transport the gateway serves through the MCP SDK, and the product's default).
func gatewayBackend(gw *kubemootv1alpha1.MCPGateway) gateway.Backend {
	return gateway.Backend{
		Service: gw.Name, Host: gw.Name + "." + gw.Namespace + ".svc.cluster.local", Port: gatewayToolPort(gw),
		Path: streamablePath, Transport: gateway.TransportStreamableHTTP,
	}
}

// metaToolNames are the gateway's own tools, listed to every caller when the gateway enables them.
func metaToolNames(gw *kubemootv1alpha1.MCPGateway) []string {
	if gw.Spec.MetaTools == nil || !gw.Spec.MetaTools.Enabled {
		return nil
	}
	return []string{metaToolSearch, metaToolLoad}
}

// authzServers are the servers the proxy can reach: those with a Service or an external endpoint. A
// stdio server with no bridge has nothing to call.
func authzServers(servers []kubemootv1alpha1.MCPServer) []gateway.Server {
	out := make([]gateway.Server, 0, len(servers))
	for i := range servers {
		if s, ok := authzServer(&servers[i]); ok {
			out = append(out, s)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func authzServer(m *kubemootv1alpha1.MCPServer) (gateway.Server, bool) {
	s, ok := authzServerAddress(m)
	s.Tools = offeredTools(m)
	return s, ok
}

// offeredTools are the tools a ready server lists, as the gateway reported them in its status.
func offeredTools(m *kubemootv1alpha1.MCPServer) []string {
	if !m.Status.Ready {
		return nil
	}
	out := make([]string, 0, len(m.Status.Tools))
	for _, t := range m.Status.Tools {
		if gateway.ValidToolName(t.Name) {
			out = append(out, t.Name)
		}
	}
	sort.Strings(out)
	return out
}

func authzServerAddress(m *kubemootv1alpha1.MCPServer) (gateway.Server, bool) {
	sse := m.Spec.Transport == kubemootv1alpha1.TransportSSE || m.Spec.Transport == kubemootv1alpha1.TransportStdio
	transport, path := gateway.TransportStreamableHTTP, streamablePath
	if sse {
		transport, path = gateway.TransportSSE, ssePath
	}
	if m.Spec.ExternalEndpoint != "" {
		return externalAuthzServer(m, transport, path)
	}
	if !shouldCreateMCPServerService(m) {
		return gateway.Server{}, false
	}
	return gateway.Server{
		Name: m.Name, Host: boundedName(m.Name) + "." + m.Namespace + ".svc.cluster.local",
		Port: mcpServerServicePort(m), Path: path, Transport: transport,
	}, true
}

func externalAuthzServer(m *kubemootv1alpha1.MCPServer, transport, defaultPath string) (gateway.Server, bool) {
	u, err := url.Parse(m.Spec.ExternalEndpoint)
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != schemeHTTPS) {
		return gateway.Server{}, false
	}
	port := int32(80)
	if u.Scheme == schemeHTTPS {
		port = 443
	}
	if p, err := strconv.ParseInt(u.Port(), 10, 32); err == nil && p > 0 {
		port = int32(p)
	}
	path := u.EscapedPath()
	if path == "" || path == "/" {
		path = defaultPath
	}
	return gateway.Server{
		Name: m.Name, Host: u.Hostname(), Port: port,
		Path: path, Transport: transport, TLS: u.Scheme == schemeHTTPS,
	}, true
}

// callerSet collects the callers of one namespace's gateway, one per ServiceAccount.
type callerSet struct {
	r         *MCPGatewayReconciler
	namespace string
	fronted   []gateway.Server
	offers    map[string][]string
	byAccount map[string]*gateway.Caller
	// agents are the accounts an agent runs as: no calling server shares one.
	agents map[string]bool
}

// authzCallers lists the ServiceAccounts that may call the gateway, each with the tools it may call on
// each server: the accounts the agents of the namespace run as, and those of the tool servers that
// name gateway tools (spec.callsTools). An account the cluster no longer has is left out: its token
// stays valid until it expires, so the rules are what stops it.
func (r *MCPGatewayReconciler) authzCallers(ctx context.Context, namespace string,
	servers []kubemootv1alpha1.MCPServer, fronted []gateway.Server) ([]gateway.Caller, error) {
	set := &callerSet{r: r, namespace: namespace, fronted: fronted, offers: toolInventory(servers),
		byAccount: map[string]*gateway.Caller{}, agents: map[string]bool{}}
	crews, err := set.addAgents(ctx)
	if err != nil {
		return nil, err
	}
	if err := set.addCallingServers(ctx, crews); err != nil {
		return nil, err
	}
	return orderedCallers(set.byAccount), nil
}

// addAgents adds each agent's account with its tools and the folder of its crew, and returns the
// folders of every crew with an agent.
func (s *callerSet) addAgents(ctx context.Context) ([]string, error) {
	agents := &kubemootv1alpha1.AgentList{}
	if err := s.r.List(ctx, agents, client.InNamespace(s.namespace)); err != nil {
		return nil, err
	}
	var crews []string
	for i := range agents.Items {
		agent := &agents.Items[i]
		s.agents[agentAccount(agent)] = true
		if !agent.DeletionTimestamp.IsZero() {
			continue
		}
		folder := crewFolder(s.namespace, agent.Labels[labelCrew])
		crews = appendUnique(crews, folder)
		caller, err := s.caller(ctx, agentAccount(agent))
		if err != nil {
			return nil, err
		}
		if caller == nil {
			continue
		}
		caller.Folders = appendUnique(caller.Folders, folder)
		tools := resolveAgentWorkspace(ctx, s.r.Client, s.r.ConfigCache, agent).tools
		addAgentRules(caller, tools.enabled, tools.disabled, s.fronted, s.offers)
	}
	return crews, nil
}

// addCallingServers adds the account of each tool server that names gateway tools, with exactly those
// tools and the folder of the server's own crew. A server whose account is refused is left out.
func (s *callerSet) addCallingServers(ctx context.Context, crews []string) error {
	servers := &kubemootv1alpha1.MCPServerList{}
	if err := s.r.List(ctx, servers, client.InNamespace(s.namespace)); err != nil {
		return err
	}
	sole, err := crewNamesIn(ctx, s.r.Client, s.namespace)
	if err != nil {
		return err
	}
	refused := refusedCallerAccounts(s.agents, servers.Items)
	for i := range servers.Items {
		server := &servers.Items[i]
		_, not := refused[serverCallerAccount(server)]
		if not || !server.DeletionTimestamp.IsZero() || !callsGateway(server) {
			continue
		}
		if err := s.addCallingServer(ctx, server, serverFolder(server, sole, crews)); err != nil {
			return err
		}
	}
	return nil
}

func (s *callerSet) addCallingServer(ctx context.Context, server *kubemootv1alpha1.MCPServer, folder string) error {
	caller, err := s.caller(ctx, serverCallerAccount(server))
	if err != nil || caller == nil {
		return err
	}
	if folder != "" {
		caller.Folders = appendUnique(caller.Folders, folder)
	}
	if caller.MetaTools == nil {
		caller.MetaTools = []string{}
	}
	for _, name := range []string{metaToolSearch, metaToolLoad} {
		if contains(server.Spec.CallsTools, name) {
			caller.MetaTools = appendUnique(caller.MetaTools, name)
		}
	}
	addAgentRules(caller, server.Spec.CallsTools, nil, s.fronted, s.offers)
	return nil
}

// serverFolder is the discussion folder of a calling server's own crew, or empty when the server has
// no crew or its crew has no agent. crewNames are the namespace's Crews, agentFolders the folders of
// the crews with agents.
func serverFolder(server *kubemootv1alpha1.MCPServer, crewNames, agentFolders []string) string {
	crew := server.Annotations[AnnotationNATSCrew]
	if crew == "" {
		crew = impliedNATSCrew(server, crewNames)
	}
	if crew == "" {
		return ""
	}
	folder := crewFolder(server.Namespace, crew)
	if !contains(agentFolders, folder) {
		return ""
	}
	return folder
}

// caller is the entry of an account, or nil for one that is never a caller: none, the namespace's
// default, or one the cluster does not have.
func (s *callerSet) caller(ctx context.Context, account string) (*gateway.Caller, error) {
	if account == "" || account == defaultAgentAccount {
		return nil, nil
	}
	if caller, ok := s.byAccount[account]; ok {
		return caller, nil
	}
	exists, err := s.r.accountExists(ctx, s.namespace, account)
	if err != nil || !exists {
		return nil, err
	}
	s.byAccount[account] = &gateway.Caller{Namespace: s.namespace, ServiceAccount: account}
	return s.byAccount[account], nil
}

// crewFolder is the "namespace/crew/" part of a crew's discussion folders, as the agent runtime builds
// them; an agent in no crew uses the runtime's placeholder.
func crewFolder(namespace, crew string) string {
	if crew == "" {
		crew = noCrewFolder
	}
	return namespace + "/" + crew + "/"
}

func appendUnique(list []string, s string) []string {
	if contains(list, s) {
		return list
	}
	return append(list, s)
}

func (r *MCPGatewayReconciler) accountExists(ctx context.Context, namespace, name string) (bool, error) {
	sa := &corev1.ServiceAccount{}
	err := r.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, sa)
	switch {
	case err == nil:
		return sa.DeletionTimestamp.IsZero(), nil
	case apierrors.IsNotFound(err):
		return false, nil
	}
	return false, err
}

// agentAccount is the ServiceAccount an agent's pod runs as.
func agentAccount(agent *kubemootv1alpha1.Agent) string {
	named := ""
	if agent.Spec.Deployment != nil {
		named = agent.Spec.Deployment.ServiceAccountName
	}
	return agentServiceAccount(agent, named)
}

func orderedCallers(byAccount map[string]*gateway.Caller) []gateway.Caller {
	out := make([]gateway.Caller, 0, len(byAccount))
	for _, c := range byAccount {
		out = append(out, *c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ServiceAccount < out[j].ServiceAccount })
	return out
}

// addAgentRules adds one agent's tool list to its account, for each server it can reach. Two
// agents of one crew share the crew's account, so a tool is allowed when any of them may call it.
func addAgentRules(c *gateway.Caller, enabled, disabled []string, fronted []gateway.Server, offers map[string][]string) {
	for _, s := range fronted {
		rule, ok := agentRule(enabled, disabled, s.Name, offers)
		if !ok {
			continue
		}
		addRule(c, s.Name, rule)
	}
}

func addRule(c *gateway.Caller, server string, rule gateway.ToolRule) {
	for i := range c.Grants {
		if c.Grants[i].Server == server {
			c.Grants[i].Rules = append(c.Grants[i].Rules, rule)
			return
		}
	}
	c.Grants = append(c.Grants, gateway.Grant{Server: server, Rules: []gateway.ToolRule{rule}})
}

// agentRule is what one agent's lists allow on one server. An empty enabled list is every tool but
// the disabled ones. A listed tool names its server ("server/tool") or is a bare name, which counts
// only on the one server that offers it: a bare name two servers offer is not given to the agent
// (ConditionToolsResolved), so the gateway does not give it either. A name a rule cannot hold is dropped.
func agentRule(enabled, disabled []string, server string, offers map[string][]string) (gateway.ToolRule, bool) {
	denied := toolsOn(disabled, server, nil)
	if len(enabled) == 0 {
		return gateway.ToolRule{All: true, Names: denied}, true
	}
	allowed := toolsOn(enabled, server, offers)
	names := make([]string, 0, len(allowed))
	for _, n := range allowed {
		if !contains(denied, n) {
			names = append(names, n)
		}
	}
	return gateway.ToolRule{Names: names}, len(names) > 0
}

// toolsOn are the tool names of the entries that apply to one server, sorted. With offers, a bare
// entry applies only when the server is the only one that offers the tool; without, to every server.
func toolsOn(entries []string, server string, offers map[string][]string) []string {
	var out []string
	for _, e := range entries {
		named, tool := toolentry.Split(e)
		if !gateway.ValidToolName(tool) {
			continue
		}
		switch {
		case named == server:
			out = append(out, tool)
		case named == "" && (offers == nil || onlyOffer(offers[tool], server)):
			out = append(out, tool)
		}
	}
	sort.Strings(out)
	return out
}

func onlyOffer(servers []string, server string) bool {
	return len(servers) == 1 && servers[0] == server
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
