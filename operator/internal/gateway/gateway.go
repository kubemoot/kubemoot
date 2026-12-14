/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

// Package gateway is the seam between Kubemoot's declarations (MCPGateway, MCPServer, Crew, Agent)
// and the product that checks every tool call. The operator derives an Input from the live
// resources and a Renderer turns it into the objects that product serves; the operator applies
// them and knows nothing else about the product. A second product is a second Renderer. The
// conformance suite in gatewaytest says what any Renderer must give.
package gateway

import (
	"fmt"
	"regexp"
	"slices"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

const (
	// Audience is the audience of the ServiceAccount token an agent presents to the gateway. A
	// projected token for it cannot be replayed against the API server or another service.
	Audience = "kubemoot-mcp-gateway"
	// TransportStreamableHTTP and TransportSSE are the MCP transports a server is reached by.
	TransportStreamableHTTP = "StreamableHTTP"
	TransportSSE            = "SSE"
	// ServiceAccountSubjectPrefix starts the subject of every ServiceAccount token.
	ServiceAccountSubjectPrefix = "system:serviceaccount:"
)

// Object is one object a renderer asks the operator to apply.
type Object = *unstructured.Unstructured

// Renderer turns an Input into the objects of one gateway product.
type Renderer interface {
	// Name names the product, for logs and status.
	Name() string
	// Render returns every object that serves the Input. It is pure: the same Input gives the same
	// objects, and it holds no state. An Input that cannot be served safely is an error, never a
	// gateway that allows more than the Input does.
	Render(in Input) ([]Object, error)
	// Kinds lists every kind Render can return, so the operator can remove what a render no
	// longer returns.
	Kinds() []schema.GroupVersionKind
}

// Input is everything a renderer needs: Kubemoot's declaration, resolved from the live resources.
type Input struct {
	// Name and Namespace are the MCPGateway's. Every object belongs to that namespace, except a
	// cluster-scoped one, whose name carries the namespace.
	Name      string
	Namespace string
	// Port is the port callers reach the gateway on.
	Port int32
	// Issuer is the issuer of the cluster's ServiceAccount tokens.
	Issuer string
	// Servers are the MCP servers the gateway fronts.
	Servers []Server
	// Callers are the ServiceAccounts that may call tools, and which tools each may call.
	Callers []Caller
}

// Server is one MCP server behind the gateway.
type Server struct {
	// Name is the MCPServer's name, and the path segment callers use: /mcp/<name>.
	Name string
	// Host and Port reach the server. Path is its MCP path, empty for /mcp.
	Host      string
	Port      int32
	Path      string
	Transport string
	// TLS is true when the server is reached over https.
	TLS bool
}

// Caller is a ServiceAccount the gateway admits.
type Caller struct {
	Namespace      string
	ServiceAccount string
	// Grants lists, for each server, the tools the account may call. A server with no grant is
	// not callable by it.
	Grants []Grant
}

// Grant is the tools one caller may call on one server: the union of its Rules.
type Grant struct {
	Server string
	Rules  []ToolRule
}

// ToolRule is one agent's tool list. With All it admits every tool but the Names; without it, only the Names.
type ToolRule struct {
	All   bool
	Names []string
}

// Subject is the subject claim of the caller's ServiceAccount token.
func (c Caller) Subject() string {
	return ServiceAccountSubjectPrefix + c.Namespace + ":" + c.ServiceAccount
}

var (
	dnsLabel = regexp.MustCompile(`^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$`)
	toolName = regexp.MustCompile(`^[A-Za-z0-9_.:-]+$`)
)

// ValidToolName reports whether a tool name may be written into a rule. A name with a quote, a space
// or any other character a rule language reads as syntax is never written.
func ValidToolName(name string) bool { return len(name) <= 128 && toolName.MatchString(name) }

// Validate refuses an Input a renderer cannot serve without writing something it did not mean.
func (in Input) Validate() error {
	if !dnsLabel.MatchString(in.Name) || !dnsLabel.MatchString(in.Namespace) {
		return fmt.Errorf("gateway %q in namespace %q is not a valid name", in.Name, in.Namespace)
	}
	if in.Issuer == "" {
		return fmt.Errorf("gateway %s/%s has no token issuer", in.Namespace, in.Name)
	}
	names := map[string]bool{}
	for _, s := range in.Servers {
		if !dnsLabel.MatchString(s.Name) || s.Host == "" || s.Port <= 0 {
			return fmt.Errorf("server %q has no valid name, host or port", s.Name)
		}
		names[s.Name] = true
	}
	for _, c := range in.Callers {
		if err := c.validate(names); err != nil {
			return err
		}
	}
	return nil
}

func (c Caller) validate(servers map[string]bool) error {
	if !dnsLabel.MatchString(c.Namespace) || !dnsLabel.MatchString(c.ServiceAccount) {
		return fmt.Errorf("caller %s/%s is not a valid ServiceAccount", c.Namespace, c.ServiceAccount)
	}
	for _, g := range c.Grants {
		if !servers[g.Server] {
			return fmt.Errorf("caller %s grants a tool on %q, which the gateway does not front", c.Subject(), g.Server)
		}
		for _, r := range g.Rules {
			if bad := slices.IndexFunc(r.Names, func(n string) bool { return !ValidToolName(n) }); bad >= 0 {
				return fmt.Errorf("caller %s names the tool %q, which a rule cannot hold", c.Subject(), r.Names[bad])
			}
		}
	}
	return nil
}
