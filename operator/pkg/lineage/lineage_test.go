/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package lineage

import (
	"errors"
	"testing"
)

var testLimits = Limits{MaxDepth: 2, MaxCallsPerThread: 4}

func rec(caller, callerThread, callee, calleeThread string, chain ...string) Record {
	hops := make([]Hop, 0, len(chain))
	for _, c := range chain {
		hops = append(hops, Hop{Crew: c})
	}
	return Record{CallerCrew: caller, CallerThread: callerThread, CalleeCrew: callee, CalleeThread: calleeThread,
		Chain: hops, Depth: len(hops) - 1}
}

// TestExtendDecidesFromTheRecords is the door's check table: the chain a thread belongs to, a
// repeated crew, the depth and the calls of a thread. A refusal is named; nothing here reads a clock.
func TestExtendDecidesFromTheRecords(t *testing.T) {
	ab := rec("a", "t1", "b", "t2", "a", "b")
	cases := []struct {
		name    string
		records []Record
		caller  string
		thread  string
		callee  string
		lim     Limits
		want    error
		depth   int
	}{
		{"a root thread calls a peer", nil, "a", "t1", "b", testLimits, nil, 1},
		{"a callee calls onward within the depth", []Record{ab}, "b", "t2", "c", testLimits, nil, 2},
		{"a call back to the root is a cycle", []Record{ab}, "b", "t2", "a", testLimits, ErrCycle, 0},
		{"a crew calling itself is a cycle", nil, "a", "t1", "a", testLimits, ErrCycle, 0},
		{"the chain may not pass the depth", []Record{ab, rec("b", "t2", "c", "t3", "a", "b", "c")},
			"c", "t3", "d", testLimits, ErrDepth, 0},
		{"depth one allows no onward call", []Record{ab}, "b", "t2", "c", Limits{MaxDepth: 1, MaxCallsPerThread: 4},
			ErrDepth, 0},
		{"the thread's calls are counted", []Record{rec("a", "t1", "b", "x1", "a", "b"), rec("a", "t1", "c", "x2", "a", "c")},
			"a", "t1", "d", Limits{MaxDepth: 2, MaxCallsPerThread: 2}, ErrCallLimit, 0},
		{"another thread's calls are not counted", []Record{rec("a", "t9", "b", "x1", "a", "b")},
			"a", "t1", "c", Limits{MaxDepth: 2, MaxCallsPerThread: 1}, nil, 1},
		{"the limit is checked before the cycle", []Record{rec("a", "t1", "b", "x1", "a", "b")},
			"a", "t1", "a", Limits{MaxDepth: 2, MaxCallsPerThread: 1}, ErrCallLimit, 0},
		{"a depth of 0 allows no call", nil, "a", "t1", "b", Limits{MaxDepth: 0, MaxCallsPerThread: 4}, ErrDepth, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			chain, depth, err := Extend(c.records, c.caller, c.thread, Hop{Crew: c.callee}, c.lim)
			if !errors.Is(err, c.want) {
				t.Fatalf("err = %v, want %v", err, c.want)
			}
			if c.want == nil && (depth != c.depth || len(chain) != c.depth+1) {
				t.Fatalf("depth %d chain %v, want depth %d", depth, chain, c.depth)
			}
		})
	}
}

func TestAnotherMootsCrewIsAnotherHop(t *testing.T) {
	records := []Record{{CallerCrew: "a", CallerThread: "t1", CalleeCrew: "b", CalleeThread: "t2",
		Chain: []Hop{{Crew: "a"}, {Crew: "b"}}}}
	chain, _, err := Extend(records, "b", "t2", Hop{Crew: "a", Moot: "other"}, testLimits)
	if err != nil || len(chain) != 3 {
		t.Fatalf("a crew of the same name in another Moot is not a cycle: %v %v", chain, err)
	}
}

func TestChainOfIgnoresARecordOfAnotherCrew(t *testing.T) {
	records := []Record{rec("a", "t1", "b", "t2", "a", "b")}
	if got := ChainOf(records, "z", "t2"); len(got) != 1 || got[0].Crew != "z" {
		t.Fatalf("a thread id that another crew's call started is not this crew's chain: %v", got)
	}
}

func TestChainOfDoesNotAliasTheRecord(t *testing.T) {
	records := []Record{rec("a", "t1", "b", "t2", "a", "b")}
	_, _, _ = Extend(records, "b", "t2", Hop{Crew: "c"}, testLimits)
	if len(records[0].Chain) != 2 {
		t.Fatalf("Extend changed the stored chain: %v", records[0].Chain)
	}
}

func TestKeysAreOneConversationsAlone(t *testing.T) {
	if Key("c1", "r1") != "lineage.c1.r1" {
		t.Fatal(Key("c1", "r1"))
	}
	if got := ConversationPrefix("c1"); got != "lineage.c1." {
		t.Fatal(got)
	}
}

func TestEveryOutcomeIsNamed(t *testing.T) {
	if len(Outcomes()) != 5 || (Record{Outcome: OutcomeCanceled}).Done() == false || (Record{}).Done() {
		t.Fatal("outcomes")
	}
}
