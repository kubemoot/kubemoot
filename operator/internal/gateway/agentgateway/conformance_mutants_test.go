/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package agentgateway_test

import (
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/kubemoot/kubemoot/operator/internal/gateway"
	"github.com/kubemoot/kubemoot/operator/internal/gateway/agentgateway/agtest"
	"github.com/kubemoot/kubemoot/operator/internal/gateway/gatewaytest"
)

// The suite is only worth having if a renderer that is wrong fails it: each mutant is a render
// with one safety property broken, and the decider the suite relies on must let the call through.
func mutantDecider(t *testing.T, mutate func(gateway.Object)) *agtest.Decider {
	t.Helper()
	in := input(caller(gateway.ToolRule{Names: []string{"echo"}}))
	objs := render(t, in)
	for _, o := range objs {
		mutate(o)
	}
	d, err := agtest.Decide(objs, in)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func token(audience string) gatewaytest.Token {
	return gatewaytest.Token{Present: true, Subject: subjectOne, Audience: audience, Issuer: testIssuer}
}

func TestMutantsAreSeen(t *testing.T) {
	t.Run("a rule that matches everything lets another tool through", mutantAllowAll)
	t.Run("a policy for another audience admits a token for it", mutantOtherAudience)
	t.Run("a policy that adds the caller header instead of setting it lets a client name itself", mutantAppendedHeader)
	t.Run("a render that keeps a removed caller still admits its token", mutantRemovedCallerKept)
}

func mutantAllowAll(t *testing.T) {
	d := mutantDecider(t, func(o gateway.Object) {
		if o.GetKind() == kindPolicy && o.GetName() == testGateway+"-mcp-authz" {
			_ = unstructured.SetNestedStringSlice(o.Object, []string{"true"}, "spec", "backend", "mcp", "authorization", "policy", "matchExpressions")
		}
	})
	if !d.Call(token(gateway.Audience), "rm-rf") {
		t.Error("the decider did not see an allow-all rule")
	}
}

func mutantOtherAudience(t *testing.T) {
	d := mutantDecider(t, func(o gateway.Object) {
		if o.GetKind() == kindPolicy && o.GetName() == testGateway+"-authn" {
			_ = unstructured.SetNestedSlice(o.Object, []any{map[string]any{
				"issuer": testIssuer, "audiences": []any{"https://kubernetes.default.svc"}}},
				"spec", "traffic", "jwtAuthentication", "providers")
		}
	})
	if !d.Call(token("https://kubernetes.default.svc"), "echo") {
		t.Error("the decider did not see the changed audience")
	}
	if d.Call(token(gateway.Audience), "echo") {
		t.Error("the decider admitted the audience the mutant no longer lists")
	}
}

func mutantAppendedHeader(t *testing.T) {
	d := mutantDecider(t, func(o gateway.Object) {
		if o.GetKind() == kindPolicy && o.GetName() == testGateway+"-authn" {
			request, _, _ := unstructured.NestedMap(o.Object, "spec", "traffic", "transformation", "request")
			request["add"] = request["set"]
			delete(request, "set")
			_ = unstructured.SetNestedMap(o.Object, request, "spec", "traffic", "transformation", "request")
		}
	})
	const forged = "system:serviceaccount:crew-a:someone-else"
	if got := d.CallerHeader(token(gateway.Audience), forged); got != forged {
		t.Errorf("the decider did not see the appended header: backend told %q", got)
	}
}

func mutantRemovedCallerKept(t *testing.T) {
	two := input(caller(gateway.ToolRule{Names: []string{"echo"}}))
	removed := two
	removed.Callers = nil
	stale, err := agtest.Decide(render(t, two), removed)
	if err != nil {
		t.Fatal(err)
	}
	if !stale.Call(token(gateway.Audience), "echo") {
		t.Error("the decider did not see the stale policy admit the removed caller")
	}
	clean, err := agtest.Decide(render(t, removed), removed)
	if err != nil {
		t.Fatal(err)
	}
	if clean.Call(token(gateway.Audience), "echo") {
		t.Error("a render of the input without the caller still admits it")
	}
}
