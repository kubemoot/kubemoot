/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package v1alpha1

import "testing"

// With no peers section, a Moot with peers: {} and no Moot at all get the same policy: no call is
// allowed, with the built-in limits.
func TestEffectivePeersOfNothingAllowsNoCall(t *testing.T) {
	var nilPeers *MootPeers
	var nilMoot *Moot
	for name, got := range map[string]EffectivePeersPolicy{
		"nil peers": nilPeers.EffectivePeers(),
		"nil moot":  nilMoot.EffectivePeers(),
		"no peers":  (&Moot{}).EffectivePeers(),
		"empty":     (&MootPeers{}).EffectivePeers(),
	} {
		if got.Enabled || got.Allows("a", "b") || got.Pairs() != 0 {
			t.Errorf("%s: a call is allowed: %+v", name, got)
		}
		if got.MaxDepth != 2 || got.MaxCallsPerThread != 4 || got.Calls == nil {
			t.Errorf("%s: built-in values wrong: %+v", name, got)
		}
	}
}

func TestEffectivePeersTakesEveryFieldTheMootSets(t *testing.T) {
	p := &MootPeers{Enabled: true, MaxDepth: i32(3), MaxCallsPerThread: i32(8), Calls: []MootPeerCall{
		{From: "chat", To: []MootPeerName{"coach", "search"}}, {From: "coach", To: []MootPeerName{"chat"}}}}
	got := p.EffectivePeers()
	if !got.Enabled || got.MaxDepth != 3 || got.MaxCallsPerThread != 8 || got.Pairs() != 3 {
		t.Fatalf("%+v", got)
	}
	for _, c := range [][2]string{{"chat", "coach"}, {"chat", "search"}, {"coach", "chat"}} {
		if !got.Allows(c[0], c[1]) {
			t.Errorf("%v is listed and not allowed", c)
		}
	}
	for _, c := range [][2]string{{"search", "chat"}, {"coach", "search"}, {"chat", "chat"}} {
		if got.Allows(c[0], c[1]) {
			t.Errorf("%v is not listed and is allowed", c)
		}
	}
}

// A policy that lists pairs and is off allows none of them, and one that is on and lists none allows none.
func TestPeersAreOffUnlessEnabledAndListed(t *testing.T) {
	calls := []MootPeerCall{{From: "a", To: []MootPeerName{"b"}}}
	if (&MootPeers{Calls: calls}).EffectivePeers().Allows("a", "b") {
		t.Error("a listed pair was allowed with enabled false")
	}
	if (&MootPeers{Enabled: true}).EffectivePeers().Allows("a", "b") {
		t.Error("a pair was allowed that no entry lists")
	}
}

func TestMootCarriesPeersTheSameWay(t *testing.T) {
	m := &Moot{Spec: MootSpec{Peers: &MootPeers{Enabled: true, Calls: []MootPeerCall{{From: "a", To: []MootPeerName{"b"}}}}}}
	if !m.EffectivePeers().Allows("a", "b") {
		t.Error("the Moot's method does not read spec.peers")
	}
}
