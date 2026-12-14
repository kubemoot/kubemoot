/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package gateway_test

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"

	"github.com/kubemoot/kubemoot/operator/internal/gateway"
)

const (
	okName  = "crew-a"
	okIssue = "https://kubernetes.default.svc.cluster.local"
)

func valid() gateway.Input {
	return gateway.Input{Name: "gw", Namespace: okName, Port: 8080, Issuer: okIssue,
		Backend: gateway.Backend{Host: "gw.crew-a.svc", Port: 8080, Transport: gateway.TransportSSE},
		Servers: []gateway.Server{{Name: "s", Host: "h", Port: 1, Tools: []string{"t"}}},
		Callers: []gateway.Caller{{Namespace: okName, ServiceAccount: "a",
			Grants: []gateway.Grant{{Server: "s", Rules: []gateway.ToolRule{{Names: []string{"t"}}}}}}}}
}

func TestValidateAcceptsAWellFormedInput(t *testing.T) {
	if err := valid().Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestValidateRefuses(t *testing.T) {
	mutate := map[string]func(*gateway.Input){
		"empty name":           func(in *gateway.Input) { in.Name = "" },
		"upper case name":      func(in *gateway.Input) { in.Namespace = "Crew" },
		"no issuer":            func(in *gateway.Input) { in.Issuer = "" },
		"no backend host":      func(in *gateway.Input) { in.Backend.Host = "" },
		"no backend port":      func(in *gateway.Input) { in.Backend.Port = 0 },
		"meta-tool with space": func(in *gateway.Input) { in.MetaTools = []string{"a b"} },
		"server without host":  func(in *gateway.Input) { in.Servers[0].Host = "" },
		"server bad name":      func(in *gateway.Input) { in.Servers[0].Name = "a b" },
		"caller bad account":   func(in *gateway.Input) { in.Callers[0].ServiceAccount = "A" },
		"unknown server":       func(in *gateway.Input) { in.Callers[0].Grants[0].Server = "zzz" },
		"tool with a quote":    func(in *gateway.Input) { in.Callers[0].Grants[0].Rules[0].Names = []string{`"`} },
		"tool with newline":    func(in *gateway.Input) { in.Callers[0].Grants[0].Rules[0].Names = []string{"a\nb"} },
		"empty tool name":      func(in *gateway.Input) { in.Callers[0].Grants[0].Rules[0].Names = []string{""} },
	}
	for name, fn := range mutate {
		t.Run(name, func(t *testing.T) {
			in := valid()
			fn(&in)
			if in.Validate() == nil {
				t.Error("accepted")
			}
		})
	}
}

func TestToolNames(t *testing.T) {
	for _, ok := range []string{"echo", "get-sum", "ns:tool", "a.b_c"} {
		if !gateway.ValidToolName(ok) {
			t.Errorf("%q refused", ok)
		}
	}
	long := make([]byte, 129)
	for i := range long {
		long[i] = 'a'
	}
	for _, bad := range []string{"", "a b", `a"b`, "a\\b", "a;b", string(long)} {
		if gateway.ValidToolName(bad) {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestSubject(t *testing.T) {
	c := gateway.Caller{Namespace: "ns", ServiceAccount: "sa"}
	if c.Subject() != "system:serviceaccount:ns:sa" {
		t.Errorf("subject = %s", c.Subject())
	}
}

func jwt(payload string) string {
	enc := base64.RawURLEncoding.EncodeToString
	return enc([]byte(`{"alg":"RS256"}`)) + "." + enc([]byte(payload)) + ".sig"
}

func TestIssuerOf(t *testing.T) {
	got, err := gateway.IssuerOf(jwt(`{"iss":"`+okIssue+`"}`) + "\n")
	if err != nil || got != okIssue {
		t.Errorf("got %q, %v", got, err)
	}
	for name, tok := range map[string]string{
		"not a jwt": "abc", "empty": "", "bad base64": "a.!!!.c", "not json": jwt("nope"), "no issuer": jwt(`{"sub":"x"}`),
	} {
		if _, err := gateway.IssuerOf(tok); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestIssuerFromFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(path, []byte(jwt(`{"iss":"`+okIssue+`"}`)), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := gateway.IssuerFromFile(path); err != nil || got != okIssue {
		t.Errorf("got %q, %v", got, err)
	}
	if _, err := gateway.IssuerFromFile(path + "-missing"); err == nil {
		t.Error("a missing file was read")
	}
}
