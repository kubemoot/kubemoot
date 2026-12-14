/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

// Package agtest decides what the objects the agentgateway renderer produced would do with a call,
// by reading them the way the proxy does: the route names the backend of a server, the Gateway's
// JWT policy admits a token, and the backend's policy rules are CEL evaluated over the token's
// subject and the tool's name. It is test support for the conformance suite and the renderer's own
// tests, and it checks the objects only: the kind test runs the same cases against a real proxy.
package agtest

import (
	"fmt"
	"strings"
	"testing"

	"github.com/google/cel-go/cel"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/kubemoot/kubemoot/operator/internal/gateway"
	"github.com/kubemoot/kubemoot/operator/internal/gateway/agentgateway"
	"github.com/kubemoot/kubemoot/operator/internal/gateway/gatewaytest"
)

// Case is the agentgateway renderer as a conformance case.
func Case(image string) gatewaytest.Case {
	return gatewaytest.Case{
		Name:     "agentgateway",
		Renderer: agentgateway.New(agentgateway.Config{JWKSProxyImage: image}),
		Decide: func(t *testing.T, objs []gateway.Object, in gateway.Input) gatewaytest.Decider {
			t.Helper()
			d, err := Decide(objs)
			if err != nil {
				t.Fatalf("reading the rendered objects: %v", err)
			}
			return d
		},
	}
}

// Decider evaluates rendered objects.
type Decider struct {
	issuer    string
	audiences []string
	strict    bool
	// backends maps a server name to the CEL rules of its backend.
	backends map[string][]cel.Program
}

// Decide reads the objects of one render.
func Decide(objs []gateway.Object) (*Decider, error) {
	d := &Decider{backends: map[string][]cel.Program{}}
	byKind := map[string][]gateway.Object{}
	for _, o := range objs {
		byKind[o.GetKind()] = append(byKind[o.GetKind()], o)
	}
	if err := d.readJWT(byKind["AgentgatewayPolicy"]); err != nil {
		return nil, err
	}
	policies := policiesByBackend(byKind["AgentgatewayPolicy"])
	for _, route := range byKind["HTTPRoute"] {
		rules, _, _ := unstructured.NestedSlice(route.Object, "spec", "rules")
		for _, r := range rules {
			if err := d.readRule(r.(map[string]any), policies); err != nil {
				return nil, err
			}
		}
	}
	return d, nil
}

func (d *Decider) readRule(rule map[string]any, policies map[string]gateway.Object) error {
	matches, _ := rule["matches"].([]any)
	refs, _ := rule["backendRefs"].([]any)
	if len(matches) != 1 || len(refs) != 1 {
		return fmt.Errorf("a route rule has %d matches and %d backends, want one of each", len(matches), len(refs))
	}
	path, _, _ := unstructured.NestedString(matches[0].(map[string]any), "path", "value")
	server := strings.TrimPrefix(path, agentgateway.RoutePrefix)
	backend, _ := refs[0].(map[string]any)["name"].(string)
	d.backends[server] = nil
	policy, ok := policies[backend]
	if !ok {
		return nil // a backend with no policy allows no tool in this reading: it has no rule
	}
	exprs, _, _ := unstructured.NestedStringSlice(policy.Object, "spec", "backend", "mcp", "authorization", "policy", "matchExpressions")
	progs, err := compile(exprs)
	if err != nil {
		return err
	}
	d.backends[server] = progs
	return nil
}

func policiesByBackend(policies []gateway.Object) map[string]gateway.Object {
	out := map[string]gateway.Object{}
	for _, p := range policies {
		if _, found, _ := unstructured.NestedMap(p.Object, "spec", "backend", "mcp", "authorization"); !found {
			continue
		}
		refs, _, _ := unstructured.NestedSlice(p.Object, "spec", "targetRefs")
		for _, r := range refs {
			if name, _ := r.(map[string]any)["name"].(string); name != "" {
				out[name] = p
			}
		}
	}
	return out
}

func (d *Decider) readJWT(policies []gateway.Object) error {
	for _, p := range policies {
		jwt, found, _ := unstructured.NestedMap(p.Object, "spec", "traffic", "jwtAuthentication")
		if !found {
			continue
		}
		d.strict = jwt["mode"] == "Strict"
		providers, _ := jwt["providers"].([]any)
		if len(providers) != 1 {
			return fmt.Errorf("the token policy has %d providers, want one", len(providers))
		}
		prov := providers[0].(map[string]any)
		d.issuer, _ = prov["issuer"].(string)
		auds, _ := prov["audiences"].([]any)
		for _, a := range auds {
			d.audiences = append(d.audiences, a.(string))
		}
		return nil
	}
	return fmt.Errorf("no token policy was rendered")
}

func compile(exprs []string) ([]cel.Program, error) {
	env, err := cel.NewEnv(cel.Variable("jwt", cel.MapType(cel.StringType, cel.DynType)),
		cel.Variable("mcp", cel.MapType(cel.StringType, cel.DynType)))
	if err != nil {
		return nil, err
	}
	var out []cel.Program
	for _, e := range exprs {
		ast, iss := env.Compile(e)
		if iss.Err() != nil {
			return nil, fmt.Errorf("rule %q: %w", e, iss.Err())
		}
		prog, err := env.Program(ast)
		if err != nil {
			return nil, err
		}
		out = append(out, prog)
	}
	return out, nil
}

// admitted is the proxy's token check: Strict refuses a missing token, one for another issuer or
// audience, and an expired one.
func (d *Decider) admitted(tok gatewaytest.Token) bool {
	if !tok.Present {
		return !d.strict
	}
	if tok.Expired || tok.Issuer != d.issuer {
		return false
	}
	for _, a := range d.audiences {
		if a == tok.Audience {
			return true
		}
	}
	return false
}

// Call implements gatewaytest.Decider.
func (d *Decider) Call(tok gatewaytest.Token, server, tool string) bool {
	if !d.admitted(tok) {
		return false
	}
	progs, ok := d.backends[server]
	if !ok {
		return false
	}
	vars := map[string]any{
		"jwt": map[string]any{"sub": tok.Subject},
		"mcp": map[string]any{"tool": map[string]any{"name": tool}},
	}
	for _, p := range progs {
		if out, _, err := p.Eval(vars); err == nil && out.Value() == true {
			return true
		}
	}
	return false
}

// List implements gatewaytest.Decider.
func (d *Decider) List(tok gatewaytest.Token, server string, offered []string) []string {
	var out []string
	for _, tool := range offered {
		if d.Call(tok, server, tool) {
			out = append(out, tool)
		}
	}
	return out
}

// Routes implements gatewaytest.Decider.
func (d *Decider) Routes(server string) bool {
	_, ok := d.backends[server]
	return ok
}
