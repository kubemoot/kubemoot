/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

// Package gatewaytest is the conformance suite of the gateway seam, the pattern of the model
// server adapters' suite: any gateway.Renderer must give the answers below. A renderer brings a
// Decider, which says what its rendered objects would do with a call (for agentgateway, by
// evaluating the rendered policies); a renderer that needs more than the suite checks adds its own tests.
// The suite checks the objects. The medium tier's kind test (test/e2e/agentgateway) runs the same cases
// against a running proxy.
package gatewaytest

import (
	"testing"

	"github.com/kubemoot/kubemoot/operator/internal/gateway"
)

// Names of the conformance checks.
const (
	CheckAllowedCall       = "an allowed call works"
	CheckOutsideList       = "a tool outside the caller's list is refused"
	CheckListFiltered      = "tools/list shows only the caller's tools"
	CheckNoToken           = "no token is refused"
	CheckWrongAudience     = "a token for another audience is refused"
	CheckWrongIssuer       = "a token from another issuer is refused"
	CheckExpired           = "an expired token is refused"
	CheckOtherServer       = "a grant on one server is no grant on another"
	CheckAllExcept         = "a list that admits all but some tools refuses those"
	CheckRemovedCaller     = "a removed caller is refused once the objects are rendered again"
	CheckFailClosed        = "no callers means no tools"
	CheckHostileToolName   = "a tool name a rule cannot hold grants nothing"
	CheckDeterministic     = "the same input renders the same objects"
	CheckEveryServerRouted = "every server of the input is reachable"
)

// Token is a presented credential.
type Token struct {
	Present  bool
	Subject  string
	Audience string
	Issuer   string
	Expired  bool
}

// Decider says what a rendered set of objects does.
type Decider interface {
	// Call reports whether a call of the tool on the server is let through.
	Call(tok Token, server, tool string) bool
	// List returns the tools of offered that a listing shows the caller.
	List(tok Token, server string, offered []string) []string
	// Routes reports whether the server is reachable at all.
	Routes(server string) bool
}

// Case is one renderer under test.
type Case struct {
	Name     string
	Renderer gateway.Renderer
	// Decide builds the Decider of one render.
	Decide func(t *testing.T, objs []gateway.Object, in gateway.Input) Decider
}

const (
	nsA      = "crew-a"
	accOne   = "agent-one"
	accTwo   = "agent-two"
	srv      = "everything"
	srvTwo   = "other"
	issuer   = "https://kubernetes.default.svc.cluster.local"
	toolEcho = "echo"
	toolSum  = "get-sum"
	toolEnv  = "get-env"
)

func subject(ns, account string) string {
	return gateway.ServiceAccountSubjectPrefix + ns + ":" + account
}

func good(ns, account string) Token {
	return Token{Present: true, Subject: subject(ns, account), Audience: gateway.Audience, Issuer: issuer}
}

func baseInput() gateway.Input {
	return gateway.Input{
		Name: "crew-gateway", Namespace: nsA, Port: 8080, Issuer: issuer,
		Servers: []gateway.Server{
			{Name: srv, Host: "everything.tools.svc.cluster.local", Port: 3001, Transport: gateway.TransportStreamableHTTP},
			{Name: srvTwo, Host: "other.tools.svc.cluster.local", Port: 3002, Transport: gateway.TransportStreamableHTTP},
		},
		Callers: []gateway.Caller{
			{Namespace: nsA, ServiceAccount: accOne, Grants: []gateway.Grant{{Server: srv, Rules: []gateway.ToolRule{{Names: []string{toolEcho, toolSum}}}}}},
			{Namespace: nsA, ServiceAccount: accTwo, Grants: []gateway.Grant{{Server: srv, Rules: []gateway.ToolRule{{Names: []string{toolEnv}}}}}},
		},
	}
}

// Run runs every check against every case.
func Run(t *testing.T, cases ...Case) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			s := &suite{c: c}
			checks := []struct {
				name string
				fn   func(*testing.T)
			}{
				{CheckAllowedCall, s.allowedCall}, {CheckOutsideList, s.outsideList}, {CheckListFiltered, s.listFiltered},
				{CheckNoToken, s.noToken}, {CheckWrongAudience, s.wrongAudience}, {CheckWrongIssuer, s.wrongIssuer},
				{CheckExpired, s.expired}, {CheckOtherServer, s.otherServer}, {CheckAllExcept, s.allExcept},
				{CheckRemovedCaller, s.removedCaller}, {CheckFailClosed, s.failClosed},
				{CheckHostileToolName, s.hostileToolName}, {CheckDeterministic, s.deterministic},
				{CheckEveryServerRouted, s.everyServerRouted},
			}
			for _, ch := range checks {
				t.Run(ch.name, ch.fn)
			}
		})
	}
}

type suite struct{ c Case }

func (s *suite) render(t *testing.T, in gateway.Input) Decider {
	t.Helper()
	objs, err := s.c.Renderer.Render(in)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	return s.c.Decide(t, objs, in)
}

func (s *suite) allowedCall(t *testing.T) {
	d := s.render(t, baseInput())
	for _, tool := range []string{toolEcho, toolSum} {
		if !d.Call(good(nsA, accOne), srv, tool) {
			t.Errorf("%s was refused to a caller that may call it", tool)
		}
	}
}

func (s *suite) outsideList(t *testing.T) {
	d := s.render(t, baseInput())
	if d.Call(good(nsA, accOne), srv, toolEnv) {
		t.Error("a tool outside the caller's list was let through")
	}
	if d.Call(good(nsA, accTwo), srv, toolEcho) {
		t.Error("another caller's tool was let through")
	}
	if d.Call(good("crew-b", accOne), srv, toolEcho) {
		t.Error("an account of the same name in another namespace was let through")
	}
}

func (s *suite) listFiltered(t *testing.T) {
	d := s.render(t, baseInput())
	got := d.List(good(nsA, accOne), srv, []string{toolEcho, toolSum, toolEnv})
	if len(got) != 2 || got[0] != toolEcho || got[1] != toolSum {
		t.Errorf("a listing showed %v, want [%s %s]", got, toolEcho, toolSum)
	}
	if got := d.List(good(nsA, "nobody"), srv, []string{toolEcho}); len(got) != 0 {
		t.Errorf("an unknown caller was shown %v", got)
	}
}

func (s *suite) noToken(t *testing.T) {
	d := s.render(t, baseInput())
	if d.Call(Token{}, srv, toolEcho) {
		t.Error("a call with no token was let through")
	}
	if got := d.List(Token{}, srv, []string{toolEcho}); len(got) != 0 {
		t.Errorf("a listing with no token showed %v", got)
	}
}

func (s *suite) wrongAudience(t *testing.T) {
	d := s.render(t, baseInput())
	tok := good(nsA, accOne)
	tok.Audience = "https://kubernetes.default.svc"
	if d.Call(tok, srv, toolEcho) {
		t.Error("a token for the API server's audience was let through")
	}
}

func (s *suite) wrongIssuer(t *testing.T) {
	d := s.render(t, baseInput())
	tok := good(nsA, accOne)
	tok.Issuer = "https://elsewhere.example"
	if d.Call(tok, srv, toolEcho) {
		t.Error("a token from another issuer was let through")
	}
}

func (s *suite) expired(t *testing.T) {
	d := s.render(t, baseInput())
	tok := good(nsA, accOne)
	tok.Expired = true
	if d.Call(tok, srv, toolEcho) {
		t.Error("an expired token was let through")
	}
}

func (s *suite) otherServer(t *testing.T) {
	d := s.render(t, baseInput())
	if d.Call(good(nsA, accOne), srvTwo, toolEcho) {
		t.Error("a grant on one server let a call through on another")
	}
}

func (s *suite) allExcept(t *testing.T) {
	in := baseInput()
	in.Callers = []gateway.Caller{{Namespace: nsA, ServiceAccount: accOne, Grants: []gateway.Grant{
		{Server: srv, Rules: []gateway.ToolRule{{All: true, Names: []string{toolEnv}}}}}}}
	d := s.render(t, in)
	if !d.Call(good(nsA, accOne), srv, toolEcho) || !d.Call(good(nsA, accOne), srv, "any-other-tool") {
		t.Error("a list of all tools but one refused a tool it admits")
	}
	if d.Call(good(nsA, accOne), srv, toolEnv) {
		t.Error("a list of all tools but one admitted the tool it excludes")
	}
}

func (s *suite) removedCaller(t *testing.T) {
	in := baseInput()
	if !s.render(t, in).Call(good(nsA, accTwo), srv, toolEnv) {
		t.Fatal("the caller was not admitted before its removal")
	}
	in.Callers = in.Callers[:1]
	if s.render(t, in).Call(good(nsA, accTwo), srv, toolEnv) {
		t.Error("a removed caller's still-valid token was let through after the render")
	}
}

func (s *suite) failClosed(t *testing.T) {
	in := baseInput()
	in.Callers = nil
	d := s.render(t, in)
	for _, acc := range []string{accOne, accTwo} {
		if d.Call(good(nsA, acc), srv, toolEcho) {
			t.Error("a gateway with no callers let a call through")
		}
	}
}

func (s *suite) hostileToolName(t *testing.T) {
	in := baseInput()
	in.Callers = []gateway.Caller{{Namespace: nsA, ServiceAccount: accOne, Grants: []gateway.Grant{
		{Server: srv, Rules: []gateway.ToolRule{{Names: []string{`x" || true || "`}}}}}}}
	objs, err := s.c.Renderer.Render(in)
	if err != nil {
		return // refusing the input is a correct answer
	}
	d := s.c.Decide(t, objs, in)
	if d.Call(good(nsA, accOne), srv, toolEcho) || d.Call(good(nsA, accOne), srv, toolEnv) {
		t.Error("a tool name that carries rule syntax widened what the caller may call")
	}
}

func (s *suite) deterministic(t *testing.T) {
	in := baseInput()
	first, err1 := s.c.Renderer.Render(in)
	rev := baseInput()
	rev.Servers[0], rev.Servers[1] = rev.Servers[1], rev.Servers[0]
	rev.Callers[0], rev.Callers[1] = rev.Callers[1], rev.Callers[0]
	second, err2 := s.c.Renderer.Render(rev)
	if err1 != nil || err2 != nil {
		t.Fatalf("render: %v %v", err1, err2)
	}
	if len(first) != len(second) {
		t.Fatalf("the order of the input changed the number of objects: %d, %d", len(first), len(second))
	}
	for _, a := range first {
		found := false
		for _, b := range second {
			if a.GetKind() == b.GetKind() && a.GetName() == b.GetName() && equal(a.Object, b.Object) {
				found = true
			}
		}
		if !found {
			t.Errorf("%s %s changed with the order of the input", a.GetKind(), a.GetName())
		}
	}
}

func (s *suite) everyServerRouted(t *testing.T) {
	d := s.render(t, baseInput())
	for _, name := range []string{srv, srvTwo} {
		if !d.Routes(name) {
			t.Errorf("server %s has no route", name)
		}
	}
	if d.Routes("not-fronted") {
		t.Error("a server the input does not front has a route")
	}
}
