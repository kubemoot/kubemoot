/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

// Package lineage is the record of who called whom inside a conversation: one Record for each
// thread a crew started on another crew through the Moot's door. The door is the only writer, so a
// caller can claim no ancestry: depth, cycles and the number of calls a thread made are decided from
// these records and never from what a caller says. Nothing here reads a clock: a limit is a count
// or a name already in the chain, and a call ends with the caller's thread, not after a time.
//
// The same record serves every later caller of a crew through the door: independent sub-crews an
// Assembler forms are reached by it, and a call that crosses to another Moot adds that Moot's name
// to each Hop. A record holds crew names, thread ids and counts, and never a question or a person.
package lineage

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
)

// The outcomes of a peer call. A call that is still running has none.
const (
	// OutcomeSettled: the callee's thread settled and its synthesis went to the caller's thread.
	OutcomeSettled = "settled"
	// OutcomeRefused: the door refused the call and said why in the answer.
	OutcomeRefused = "refused"
	// OutcomeFailed: the callee's thread ended without a synthesis.
	OutcomeFailed = "failed"
	// OutcomeUnavailable: the callee crew was gone or not ready, so no thread started.
	OutcomeUnavailable = "unavailable"
	// OutcomeCanceled: the caller's thread settled or was stopped first, so the door stopped the callee's.
	OutcomeCanceled = "canceled"
)

// Outcomes lists every outcome, in the order the docs name them.
func Outcomes() []string {
	return []string{OutcomeSettled, OutcomeRefused, OutcomeFailed, OutcomeUnavailable, OutcomeCanceled}
}

// KeyPrefix starts the key of every lineage record: lineage.<conversation>.<requestId>.
const KeyPrefix = "lineage."

// Key is the key of the record of one call in the door's owner bucket.
func Key(conversation, requestID string) string { return ConversationPrefix(conversation) + requestID }

// ConversationPrefix starts the key of every record of one conversation.
func ConversationPrefix(conversation string) string { return KeyPrefix + conversation + "." }

// Hop names one crew of a chain. Moot is empty for a crew of this Moot and names the Moot when a call
// crossed to another.
type Hop struct {
	Crew string `json:"crew"`
	Moot string `json:"moot,omitempty"`
}

// Record is one peer call the door admitted.
type Record struct {
	// RequestID names the call: the door puts it on the callee's request and the callee's coordinator
	// copies it onto the thread it starts, which is how the door joins the thread to this record.
	RequestID string `json:"requestId"`
	// Conversation is the conversation both threads belong to.
	Conversation string `json:"conversation"`
	// CallerCrew and CallerThread are the thread that made the call.
	CallerCrew   string `json:"callerCrew"`
	CallerThread string `json:"callerThread"`
	// CallerChannel is the channel of the caller's thread, where the door puts the answer.
	CallerChannel string `json:"callerChannel,omitempty"`
	// CalleeCrew is the crew called. CalleeThread is the thread it started, empty until the door joined it,
	// and CalleeChannel is the channel that thread is on.
	CalleeCrew    string `json:"calleeCrew"`
	CalleeThread  string `json:"calleeThread,omitempty"`
	CalleeChannel string `json:"calleeChannel,omitempty"`
	// Chain runs from the crew that began the chain to the callee, so its last hop is the callee.
	Chain []Hop `json:"chain"`
	// Depth is the number of calls in the chain, which is len(Chain)-1.
	Depth int `json:"depth"`
	// StopRequested says the caller's thread closed and the callee's thread was asked to stop: the call is
	// not canceled until the callee's thread has closed, and a restarted door takes the call up from here.
	StopRequested bool `json:"stopRequested,omitempty"`
	// Outcome is how the call ended, empty while it runs.
	Outcome string `json:"outcome,omitempty"`
}

// Done reports whether the call has ended.
func (r Record) Done() bool { return r.Outcome != "" }

// Limits are the numbers a call is held to.
type Limits struct {
	// MaxDepth is the most calls in a chain.
	MaxDepth int
	// MaxCallsPerThread is the most calls one thread may make.
	MaxCallsPerThread int
}

// Refusals of Extend; each answers a call the lineage forbids.
var (
	// ErrCycle means the callee is already in the chain.
	ErrCycle = errors.New("the crew is already in the chain of this call")
	// ErrDepth means the call would make the chain longer than the limit.
	ErrDepth = errors.New("the chain of calls would be longer than the limit")
	// ErrCallLimit means the thread has made as many calls as it may.
	ErrCallLimit = errors.New("the thread has made as many calls as it may")
)

// ErrExists means a record with that RequestID is already stored.
var ErrExists = errors.New("a record with this request id exists")

// Store keeps the records of a conversation. The door writes; every other holder reads.
type Store interface {
	// Put writes the record, replacing one with the same RequestID.
	Put(ctx context.Context, r Record) error
	// Create writes the record only when none has its RequestID, and returns ErrExists when one has. It is
	// the compare-and-set that makes the claim of a call atomic across replicas of the door.
	Create(ctx context.Context, r Record) error
	// Of lists the records of a conversation, in no particular order.
	Of(ctx context.Context, conversation string) ([]Record, error)
	// All lists every record the store holds, which a restarted door reads to take up the calls that have
	// not ended.
	All(ctx context.Context) ([]Record, error)
	// Erase removes every record of a conversation.
	Erase(ctx context.Context, conversation string) error
}

// ChainOf is the chain a thread belongs to: the chain of the record whose callee thread it is, or,
// for a thread no record names (one a person started), the thread's own crew alone.
func ChainOf(records []Record, crew, thread string) []Hop {
	for _, r := range records {
		if r.CalleeThread == thread && r.CalleeCrew == crew {
			return slices.Clone(r.Chain)
		}
	}
	return []Hop{{Crew: crew}}
}

// CallsBy counts the calls a thread has made.
func CallsBy(records []Record, crew, thread string) int {
	n := 0
	for _, r := range records {
		if r.CallerThread == thread && r.CallerCrew == crew {
			n++
		}
	}
	return n
}

// Extend decides a call from callerCrew's thread to callee. It returns the chain and the depth the
// new record holds, or the refusal that applies. The checks run in this order, and the first
// refusal is the answer: the call limit of the thread, a repeat of the callee in the chain, the
// depth. records are the conversation's records as the door holds them.
func Extend(records []Record, callerCrew, callerThread string, callee Hop, lim Limits) ([]Hop, int, error) {
	if CallsBy(records, callerCrew, callerThread) >= lim.MaxCallsPerThread {
		return nil, 0, fmt.Errorf("%w (%d)", ErrCallLimit, lim.MaxCallsPerThread)
	}
	chain := ChainOf(records, callerCrew, callerThread)
	if slices.Contains(chain, callee) {
		return nil, 0, ErrCycle
	}
	chain = append(chain, callee)
	if depth := len(chain) - 1; depth > lim.MaxDepth {
		return nil, 0, fmt.Errorf("%w (%d)", ErrDepth, lim.MaxDepth)
	}
	return chain, len(chain) - 1, nil
}

// CrewsBeside are the other crews that hold threads of the conversation the records belong to: every caller
// and callee of a call, other than the crew itself, sorted and without repeats. A conversation's controls and
// its export reach those crews through this, and nothing a request says.
func CrewsBeside(records []Record, crew string) []string {
	seen := map[string]bool{}
	var out []string
	for _, r := range records {
		for _, name := range []string{r.CallerCrew, r.CalleeCrew} {
			if name != "" && name != crew && !seen[name] {
				seen[name] = true
				out = append(out, name)
			}
		}
	}
	sort.Strings(out)
	return out
}

// Claim admits one call of a thread by writing its record at the first free slot, which names the call:
// the request id is the caller's thread and the slot's number. A slot is created, never overwritten, so
// callers racing on one thread, in one door or in several, get distinct slots, and a thread holds at most
// limit calls: a thread whose slots are all taken gets ErrCallLimit. The record in r is stored with its
// RequestID set, and the stored record is returned.
func Claim(ctx context.Context, store Store, r Record, limit int) (Record, error) {
	for slot := 0; slot < limit; slot++ {
		r.RequestID = fmt.Sprintf("%s-c%d", r.CallerThread, slot)
		err := store.Create(ctx, r)
		if err == nil {
			return r, nil
		}
		if !errors.Is(err, ErrExists) {
			return Record{}, err
		}
	}
	return Record{}, ErrCallLimit
}
