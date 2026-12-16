/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package conversationexport

import (
	"context"
	"errors"
	"testing"

	"github.com/kubemoot/kubemoot/operator/pkg/crewscope"
)

type heldByCrew map[string]Held

func (h heldByCrew) Held(_ context.Context, scope crewscope.Scope, _ string) (Held, error) {
	v, ok := h[scope.Crew]
	if !ok {
		return Held{}, ErrNotHeld
	}
	if v.Turns == nil && v.Receipts == nil && v.Files == nil && v.Messages == nil {
		return Held{}, errors.New("store down")
	}
	return v, nil
}

type besideCrews struct {
	crews []string
	err   error
}

func (b besideCrews) Beside(_ context.Context, scope crewscope.Scope, _ string) ([]crewscope.Scope, error) {
	out := make([]crewscope.Scope, 0, len(b.crews))
	for _, c := range b.crews {
		out = append(out, crewscope.Scope{Namespace: scope.Namespace, Crew: c})
	}
	return out, b.err
}

func turnOf(thread string) Held {
	return Held{Turns: []Turn{{ThreadID: thread}}, Receipts: map[string][]byte{thread: []byte("r")},
		Messages: map[string][]Message{thread: {{ID: thread + "-m"}}}}
}

func TestAPeerCrewsPartIsPartOfTheConversationsExport(t *testing.T) {
	src := WithPeers(heldByCrew{"a": turnOf("ta"), "b": turnOf("tb")}, besideCrews{crews: []string{"b"}})
	held, err := src.Held(context.Background(), crewscope.Scope{Namespace: "ns", Crew: "a"}, "c1")
	if err != nil || len(held.Turns) != 2 || held.Turns[1].ThreadID != "tb" ||
		len(held.Receipts) != 2 || len(held.Messages) != 2 {
		t.Fatalf("%+v %v", held, err)
	}
}

func TestAPeerThatExpiredIsSkippedAndAFailureIsAnError(t *testing.T) {
	ctx := context.Background()
	a := crewscope.Scope{Namespace: "ns", Crew: "a"}
	held, err := WithPeers(heldByCrew{"a": turnOf("ta")}, besideCrews{crews: []string{"gone"}}).Held(ctx, a, "c1")
	if err != nil || len(held.Turns) != 1 {
		t.Fatalf("an expired peer: %+v %v", held, err)
	}
	if _, err := WithPeers(heldByCrew{"a": turnOf("ta"), "b": {}}, besideCrews{crews: []string{"b"}}).Held(ctx, a, "c1"); err == nil {
		t.Fatal("a peer store that could not be read was taken for empty")
	}
	if _, err := WithPeers(heldByCrew{"a": turnOf("ta")}, besideCrews{err: errors.New("lineage down")}).Held(ctx, a, "c1"); err == nil {
		t.Fatal("an unreadable lineage was taken for none")
	}
	if _, err := WithPeers(heldByCrew{}, besideCrews{crews: []string{"b"}}).Held(ctx, a, "c1"); !errors.Is(err, ErrNotHeld) {
		t.Fatalf("the crew's own part not held: %v", err)
	}
}
