/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package peerpolicy

import "testing"

func TestTheDefaultAllowsNoCall(t *testing.T) {
	p := Default()
	if p.Allows("a", "b") || p.Pairs() != 0 || p.MaxDepth != 2 || p.MaxCallsPerThread != 4 {
		t.Fatalf("%+v", p)
	}
}

func TestAPairIsAllowedOnlyWhenOnAndListed(t *testing.T) {
	p := Policy{Enabled: true, Calls: map[string][]string{"a": {"b", "c"}}, MaxDepth: 2, MaxCallsPerThread: 4}
	for _, c := range []struct {
		from, to string
		want     bool
	}{{"a", "b", true}, {"a", "c", true}, {"b", "a", false}, {"a", "d", false}, {"", "", false}, {"a", "", false}} {
		if got := p.Allows(c.from, c.to); got != c.want {
			t.Errorf("Allows(%q, %q) = %v", c.from, c.to, got)
		}
	}
	p.Enabled = false
	if p.Allows("a", "b") {
		t.Error("a policy that is off allows no pair, listed or not")
	}
	if p.Pairs() != 2 {
		t.Errorf("pairs %d", p.Pairs())
	}
}

func TestParseReadsWhatMarshalWrote(t *testing.T) {
	in := Policy{Enabled: true, Calls: map[string][]string{"a": {"b"}}, MaxDepth: 3, MaxCallsPerThread: 8}
	data, err := in.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	out, err := Parse(data)
	if err != nil || !out.Allows("a", "b") || out.MaxDepth != 3 || out.MaxCallsPerThread != 8 {
		t.Fatalf("%+v %v", out, err)
	}
}

func TestAnUnreadablePolicyAllowsNoCall(t *testing.T) {
	for name, data := range map[string]string{
		"empty": "", "not json": "{", "depth 0": `{"enabled":true,"calls":{"a":["b"]},"maxDepth":0,"maxCallsPerThread":4}`,
		"depth 6":  `{"enabled":true,"calls":{"a":["b"]},"maxDepth":6,"maxCallsPerThread":4}`,
		"calls 17": `{"enabled":true,"calls":{"a":["b"]},"maxDepth":2,"maxCallsPerThread":17}`,
		"calls 0":  `{"enabled":true,"calls":{"a":["b"]},"maxDepth":2,"maxCallsPerThread":0}`,
	} {
		p, err := Parse([]byte(data))
		if err == nil || p.Enabled || p.Allows("a", "b") {
			t.Errorf("%s: %+v %v", name, p, err)
		}
	}
}

func TestAPolicyWithNoCallsKeyReadsAsEmpty(t *testing.T) {
	p, err := Parse([]byte(`{"enabled":false,"maxDepth":2,"maxCallsPerThread":4}`))
	if err != nil || p.Calls == nil || p.Allows("a", "b") {
		t.Fatalf("%+v %v", p, err)
	}
}
