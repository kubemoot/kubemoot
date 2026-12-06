/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

// Package crewmemory maps the facts the Moot store exports for one scope (the Moot's, a crew's or a
// person's) to the Fact the OMPI export builds from. It reads nothing itself: the store owns the
// data, and a caller hands over what the store's export returned.
package crewmemory

import (
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/kubemoot/kubemoot/operator/pkg/crewscope"
	"github.com/kubemoot/kubemoot/operator/pkg/mootstore"
)

// The attributes the agent runtime writes on a fact.
const (
	attrTopic     = "topic"
	attrKey       = "key"
	attrLearnedBy = "learnedBy"
	// AttrWriterKind says what kind of writer a fact has. Only the operator sets it, on a fact a person
	// wrote or edited by hand through its memory API; the agent runtime never writes it.
	AttrWriterKind = "writerKind"
	// WriterKindHuman is the writer kind of a fact a person wrote or edited by hand.
	WriterKindHuman = "human"
)

// Fact is one memory fact as an export shows it.
type Fact struct {
	// Scope names the namespace, and the crew for a crew's fact. The Crew is empty for a fact of
	// the Moot's scope and for a person's.
	Scope crewscope.Scope
	// Principal is the id of the person a person-scope fact is about, empty for any other fact. It
	// is a keyed hash, never a name, subject or token.
	Principal string
	Topic     string
	Key       string
	Value     string
	LearnedBy string
	// LearnedByHuman is true when the fact carries the operator's mark that a person wrote or edited it.
	// It is never inferred from LearnedBy: an agent may have any name, "administrator" included.
	LearnedByHuman bool
	// LearnedAt, UsedAt and Recorded are the store's created, used and updated times; zero when the
	// store did not report one.
	LearnedAt time.Time
	UsedAt    time.Time
	Recorded  time.Time
	// ExpiresAt is when the fact ages out unless it is used again; zero when it never does.
	ExpiresAt time.Time
	// Revision is zero: the store keeps no revision number.
	Revision uint64
}

// Skipped names a fact that was read but could not be turned into a fact, and why. A skipped
// entry is reported, never dropped without a trace.
type Skipped struct {
	Key    string
	Reason string
}

// WriterAdministrator is the writer recorded for a fact an administrator wrote or edited by hand, through
// the operator's memory API. The store keeps no name for the administrator, so a copy of the fact names the
// role, never a person.
const WriterAdministrator = "administrator"

// MarkHumanWrite labels attrs as a person's hand edit: the writer is the administrator role and the writer
// kind is human. The operator sets both after the caller's own labels, so neither can be forged by them.
func MarkHumanWrite(attrs map[string]string) {
	attrs[attrLearnedBy], attrs[AttrWriterKind] = WriterAdministrator, WriterKindHuman
}

// ReadResult is what FromStore found: the facts in order and the entries it skipped.
type ReadResult struct {
	Facts   []Fact
	Skipped []Skipped
}

// FromStore maps the facts the store exported for one scope. kind is the scope (mootstore.ScopeMoot,
// ScopeCrew or ScopePerson) and ref the crew or the person; namespace is the Moot's. A fact with no
// id or no text is listed in Skipped, never fatal: one bad entry must not hide the rest.
func FromStore(namespace, kind, ref string, facts []mootstore.Fact) ReadResult {
	scope := crewscope.Scope{Namespace: namespace}
	person := ""
	switch kind {
	case mootstore.ScopeCrew:
		scope.Crew = ref
	case mootstore.ScopePerson:
		person = ref
	}
	var res ReadResult
	for _, sf := range facts {
		f, err := factOf(scope, person, sf)
		if err != nil {
			res.Skipped = append(res.Skipped, Skipped{Key: sf.ID, Reason: err.Error()})
			continue
		}
		res.Facts = append(res.Facts, f)
	}
	SortFacts(res.Facts)
	return res
}

func factOf(scope crewscope.Scope, person string, sf mootstore.Fact) (Fact, error) {
	if sf.ID == "" {
		return Fact{}, errors.New("fact has no id")
	}
	if sf.Text == "" {
		return Fact{}, errors.New("fact has no text")
	}
	topic, key := sf.Attributes[attrTopic], sf.Attributes[attrKey]
	if topic == "" || key == "" {
		// A fact written without the runtime's attributes is named by its id.
		topic, key = splitID(sf.ID)
	}
	return Fact{
		Scope: scope, Principal: person, Topic: topic, Key: key, Value: sf.Text,
		LearnedBy: sf.Attributes[attrLearnedBy], LearnedByHuman: sf.Attributes[AttrWriterKind] == WriterKindHuman,
		LearnedAt: sf.CreatedAt.UTC(), UsedAt: sf.UsedAt.UTC(), Recorded: sf.UpdatedAt.UTC(),
		ExpiresAt: expiryOf(sf.ExpiresAt),
	}, nil
}

// splitID splits an id "<topic>/<key>"; an id with no slash is a key under the topic "fact".
func splitID(id string) (topic, key string) {
	topic, key, ok := strings.Cut(id, "/")
	if !ok {
		return "fact", id
	}
	return topic, key
}

// StoreKey names the fact within its scope: <namespace>.crew.<crew>.<topic>.<key> for a crew's,
// <namespace>.moot.<topic>.<key> for the Moot's and <namespace>.person.<principalId>.<topic>.<key>
// for a person's. The scope word is explicit, so a crew called moot shares nothing with the Moot.
func (f Fact) StoreKey() string {
	ns := f.Scope.Namespace
	switch {
	case f.Principal != "":
		return ns + ".person." + f.Principal + "." + f.Topic + "." + f.Key
	case f.Scope.Crew != "":
		return ns + ".crew." + f.Scope.Crew + "." + f.Topic + "." + f.Key
	}
	return ns + ".moot." + f.Topic + "." + f.Key
}

// SortFacts orders facts by topic, then key, then the Moot's before a crew's before a person's, so
// the order does not depend on how they were read.
func SortFacts(facts []Fact) {
	sort.Slice(facts, func(i, j int) bool {
		if facts[i].Topic != facts[j].Topic {
			return facts[i].Topic < facts[j].Topic
		}
		if facts[i].Key != facts[j].Key {
			return facts[i].Key < facts[j].Key
		}
		return facts[i].StoreKey() < facts[j].StoreKey()
	})
}

func expiryOf(t *time.Time) time.Time {
	if t == nil {
		return time.Time{}
	}
	return t.UTC()
}
