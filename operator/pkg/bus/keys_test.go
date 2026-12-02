/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package bus

import (
	"strings"
	"testing"
)

func TestKeyToken_matchesTheAgentRuntimeEncoding(t *testing.T) {
	cases := map[string]string{
		"qwen3:14b":       "qwen3_3a14b",
		"crew-ns/agent-a": "crew-ns_2fagent-a",
		"":                "_",
		"model.v2":        "model_2ev2",
		"caf\u00e9":       "caf_e9",
		"\u4e2d":          "__4e2d",
		// Outside the Basic Multilingual Plane: two UTF-16 surrogates, as Java iterates chars.
		"\U0001F600": "__d83d__de00",
	}
	for in, want := range cases {
		if got := KeyToken(in); got != want {
			t.Errorf("KeyToken(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPerformanceKey(t *testing.T) {
	key := PerformanceKey("gpu-a", "qwen3:8b", "crew/a")
	if key != "gpu-a.qwen3_3a8b.crew_2fa" {
		t.Errorf("key: %q", key)
	}
	if !strings.HasPrefix(key, PerformanceKeyPrefix("gpu-a")) || strings.HasPrefix(key, PerformanceKeyPrefix("gpu")) {
		t.Errorf("prefix does not pick out exactly the server's entries: %q", key)
	}
}

func TestConversationKeys(t *testing.T) {
	// An owner record belongs to the namespace and the conversation, never to a crew.
	if got := ConversationOwnerKey("ns", "c1"); got != "own.ns.c1" {
		t.Errorf("owner key %q", got)
	}
	if got := ConversationHistoryKey("ns", "crew", "c1"); got != "conv.ns.crew.c1" {
		t.Errorf("history key %q", got)
	}
	// The owner prefix of one namespace never matches another namespace's records or a history.
	prefix := ConversationOwnerPrefix("ns")
	for _, other := range []string{ConversationOwnerKey("ns2", "c"), ConversationOwnerKey("nsx", "c"), ConversationHistoryKey("ns", "crew", "c")} {
		if strings.HasPrefix(other, prefix) {
			t.Errorf("%s matches %s", other, prefix)
		}
	}
	if !strings.HasPrefix(ConversationOwnerKey("ns", "c"), prefix) {
		t.Error("an owner key starts with its namespace's prefix")
	}
}

func TestConversationIDOfHistoryKey(t *testing.T) {
	cases := map[string]string{
		ConversationHistoryKey("ns", "crew-a", "c1"):  "c1",
		ConversationHistoryKey("ns", "crew-b", "c1"):  "c1",
		ConversationHistoryKey("other", "crew", "c1"): "",
		ConversationOwnerKey("ns", "c1"):              "",
		"conv.ns.nocrewdot":                           "",
		"":                                            "",
	}
	for key, want := range cases {
		if got := ConversationIDOfHistoryKey("ns", key); got != want {
			t.Errorf("ConversationIDOfHistoryKey(%q) = %q, want %q", key, got, want)
		}
	}
}

func TestDecodeConversationOwner(t *testing.T) {
	owner, ok := DecodeConversationOwner([]byte(`{"owner":{"kind":"kubernetes","issuer":"kubernetes","id":"abc"}}`))
	if !ok || owner.ID != "abc" || owner.Kind != PrincipalKindKubernetes {
		t.Fatalf("%+v %v", owner, ok)
	}
	if o, ok := DecodeConversationOwner([]byte(`{"owner":{"kind":"anonymous"}}`)); !ok || o.Kind != PrincipalKindAnonymous {
		t.Fatalf("an anonymous owner is an owner: %+v %v", o, ok)
	}
	for _, bad := range []string{"", "{not json", "{}", `{"owner":{}}`, `[]`} {
		if _, ok := DecodeConversationOwner([]byte(bad)); ok {
			t.Errorf("%q must own nothing", bad)
		}
	}
}
