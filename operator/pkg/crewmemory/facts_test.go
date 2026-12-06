/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package crewmemory

import (
	"testing"
	"time"

	"github.com/kubemoot/kubemoot/operator/pkg/mootstore"
)

var (
	created = time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	updated = time.Date(2026, 12, 2, 8, 0, 0, 0, time.UTC)
)

func storeFact(id, text string, attrs map[string]string) mootstore.Fact {
	return mootstore.Fact{ID: id, Text: text, Attributes: attrs, CreatedAt: created, UpdatedAt: updated, UsedAt: updated}
}

func TestFromStoreMapsTheRuntimesAttributes(t *testing.T) {
	res := FromStore("team-a", mootstore.ScopeCrew, "scout", []mootstore.Fact{
		storeFact("hw/gpu0", "RTX", map[string]string{"topic": "hw", "key": "gpu0", "learnedBy": "analyst"}),
	})
	if len(res.Facts) != 1 || len(res.Skipped) != 0 {
		t.Fatalf("result %+v", res)
	}
	f := res.Facts[0]
	if f.Topic != "hw" || f.Key != "gpu0" || f.Value != "RTX" || f.LearnedBy != "analyst" {
		t.Fatalf("fact %+v", f)
	}
	if f.Scope.Crew != "scout" || f.Scope.Namespace != "team-a" || f.Principal != "" {
		t.Fatalf("scope %+v", f)
	}
}

func TestFromStoreMapsTheStoresTimes(t *testing.T) {
	res := FromStore("team-a", mootstore.ScopeCrew, "scout", []mootstore.Fact{storeFact("hw/gpu0", "RTX", nil)})
	f := res.Facts[0]
	if !f.LearnedAt.Equal(created) || !f.Recorded.Equal(updated) || !f.UsedAt.Equal(updated) {
		t.Fatalf("times %+v", f)
	}
}

func TestFromStoreNamesAFactWithoutAttributesByItsID(t *testing.T) {
	res := FromStore("team-a", mootstore.ScopeMoot, "", []mootstore.Fact{
		storeFact("net/dns", "coredns", nil), storeFact("bare", "x", nil),
	})
	if len(res.Facts) != 2 {
		t.Fatalf("facts %+v", res.Facts)
	}
	for _, f := range res.Facts {
		if f.Scope.Crew != "" {
			t.Errorf("a Moot fact has crew %q", f.Scope.Crew)
		}
	}
	if res.Facts[0].Topic != "fact" || res.Facts[0].Key != "bare" || res.Facts[1].Topic != "net" {
		t.Fatalf("names %+v", res.Facts)
	}
}

func TestFromStoreReportsWhatItCannotUse(t *testing.T) {
	res := FromStore("team-a", mootstore.ScopeCrew, "scout", []mootstore.Fact{
		storeFact("", "no id", nil), storeFact("a/b", "", nil), storeFact("a/c", "ok", nil),
	})
	if len(res.Facts) != 1 || len(res.Skipped) != 2 {
		t.Fatalf("result %+v", res)
	}
}

func TestAPersonsFactCarriesThePerson(t *testing.T) {
	res := FromStore("team-a", mootstore.ScopePerson, "p1", []mootstore.Fact{storeFact("a/b", "t", nil)})
	if res.Facts[0].Principal != "p1" || res.Facts[0].Scope.Crew != "" {
		t.Fatalf("fact %+v", res.Facts[0])
	}
}

func TestStoreKeysDifferByScopeWord(t *testing.T) {
	keys := map[string]bool{}
	for _, c := range []struct{ kind, ref string }{
		{mootstore.ScopeMoot, ""}, {mootstore.ScopeCrew, "moot"}, {mootstore.ScopePerson, "moot"},
	} {
		f := FromStore("ns", c.kind, c.ref, []mootstore.Fact{storeFact("t/k", "v", nil)}).Facts[0]
		keys[f.StoreKey()] = true
	}
	if len(keys) != 3 {
		t.Fatalf("scopes share a key: %v", keys)
	}
}

func TestSortFactsIsStable(t *testing.T) {
	facts := []Fact{{Topic: "b", Key: "a"}, {Topic: "a", Key: "z"}, {Topic: "a", Key: "b"}}
	SortFacts(facts)
	if facts[0].Key != "b" || facts[1].Key != "z" || facts[2].Topic != "b" {
		t.Fatalf("order %+v", facts)
	}
}

func TestFromStoreReadsTheHumanMarkAndNotTheName(t *testing.T) {
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	facts := []mootstore.Fact{
		{ID: "a/one", Text: "t", CreatedAt: at, Attributes: map[string]string{attrLearnedBy: WriterAdministrator}},
		{ID: "a/two", Text: "t", CreatedAt: at, Attributes: map[string]string{
			attrLearnedBy: WriterAdministrator, AttrWriterKind: WriterKindHuman}},
		{ID: "a/three", Text: "t", CreatedAt: at, Attributes: map[string]string{AttrWriterKind: "robot"}},
	}
	got := map[string]bool{}
	for _, f := range FromStore("ns", mootstore.ScopeMoot, "", facts).Facts {
		got[f.Key] = f.LearnedByHuman
	}
	if got["one"] || !got["two"] || got["three"] {
		t.Errorf("only the marked fact is a person's: %v", got)
	}
}

func TestMarkHumanWriteWinsOverTheCallersLabels(t *testing.T) {
	attrs := map[string]string{attrLearnedBy: "someone", AttrWriterKind: "agent"}
	MarkHumanWrite(attrs)
	if attrs[attrLearnedBy] != WriterAdministrator || attrs[AttrWriterKind] != WriterKindHuman {
		t.Errorf("attrs = %v", attrs)
	}
}
