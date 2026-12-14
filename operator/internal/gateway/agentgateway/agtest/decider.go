/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

// Package agtest decides what the objects the agentgateway renderer produced would do with a call,
// by reading them the way the proxy does: the route names the one backend, the Gateway's
// JWT policy admits a token and sets the caller header, and the backend's policy rules are CEL
// evaluated over the token's subject and the tool's name. It is test support for the conformance suite and the renderer's own
// tests, and it checks the objects only: the kind test runs the same cases against a real proxy.
package agtest

import (
	"fmt"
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
			d, err := Decide(objs, in)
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
	// header and headerExpr are the caller header the Gateway sets, and the CEL that gives its value.
	header     string
	headerExpr cel.Program
	// headerAppends is true when the policy adds the header to what the client sent instead of
	// replacing it: the backend then reads the client's value first.
	headerAppends bool
	// rules are the CEL rules of the one backend, nil when no route reaches it.
	rules  []cel.Program
	routed bool
	// servers are the servers the input fronts.
	servers map[string]bool
}

// Decide reads the objects of one render, made for the input.
func Decide(objs []gateway.Object, in gateway.Input) (*Decider, error) {
	d := &Decider{servers: map[string]bool{}}
	for _, s := range in.Servers {
		d.servers[s.Name] = true
	}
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
	if path == agentgateway.PersonToolsPath {
		return nil // a REST route to the backend's Service: no tool is called by it
	}
	if path != agentgateway.RoutePath {
		return fmt.Errorf("a route rule matches %q, want %q", path, agentgateway.RoutePath)
	}
	d.routed = true
	backend, _ := refs[0].(map[string]any)["name"].(string)
	policy, ok := policies[backend]
	if !ok {
		return nil // a backend with no policy allows no tool in this reading: it has no rule
	}
	exprs, _, _ := unstructured.NestedStringSlice(policy.Object, "spec", "backend", "mcp", "authorization", "policy", "matchExpressions")
	progs, err := compile(exprs)
	if err != nil {
		return err
	}
	d.rules = progs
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
		if err := d.readHeader(p); err != nil {
			return err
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

// readHeader reads the request header the policy writes, and the CEL of its value. A header the
// policy "set"s replaces the client's; one it "add"s sits after it.
func (d *Decider) readHeader(p gateway.Object) error {
	for _, mode := range []string{"set", "add"} {
		entries, _, _ := unstructured.NestedSlice(p.Object, "spec", "traffic", "transformation", "request", mode)
		for _, e := range entries {
			entry, _ := e.(map[string]any)
			d.header, _ = entry["name"].(string)
			d.headerAppends = mode == "add"
			expr, _ := entry["value"].(string)
			progs, err := compile([]string{expr})
			if err != nil {
				return err
			}
			d.headerExpr = progs[0]
		}
	}
	return nil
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
func (d *Decider) Call(tok gatewaytest.Token, name string) bool {
	if !d.admitted(tok) || !d.routed {
		return false
	}
	vars := map[string]any{
		"jwt": map[string]any{"sub": tok.Subject},
		"mcp": map[string]any{"tool": map[string]any{"name": name}},
	}
	for _, p := range d.rules {
		if out, _, err := p.Eval(vars); err == nil && out.Value() == true {
			return true
		}
	}
	return false
}

// List implements gatewaytest.Decider.
func (d *Decider) List(tok gatewaytest.Token, offered []string) []string {
	var out []string
	for _, name := range offered {
		if d.Call(tok, name) {
			out = append(out, name)
		}
	}
	return out
}

// Routes implements gatewaytest.Decider: a route reaches the backend, which fronts the server.
func (d *Decider) Routes(server string) bool { return d.routed && d.servers[server] }

// CallerHeader implements gatewaytest.Decider. A policy that sets the header replaces what the
// client sent, which is never read; one that only adds it leaves the client's value first, and the
// backend reads that.
func (d *Decider) CallerHeader(tok gatewaytest.Token, clientSent string) string {
	if !d.admitted(tok) || d.header != gateway.CallerHeader || d.headerExpr == nil {
		return ""
	}
	if d.headerAppends && clientSent != "" {
		return clientSent
	}
	out, _, err := d.headerExpr.Eval(map[string]any{"jwt": map[string]any{"sub": tok.Subject},
		"mcp": map[string]any{}})
	if err != nil {
		return ""
	}
	v, _ := out.Value().(string)
	return v
}
