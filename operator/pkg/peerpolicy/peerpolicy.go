/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

// Package peerpolicy is the policy for crews that call other crews of a Moot, in the form the
// operator writes for the Moot's door and the door reads. It is the one definition: the Moot's
// EffectivePeers returns this type, and the door parses what the operator wrote into it, so the
// two cannot drift. A policy that cannot be read allows no call.
package peerpolicy

import (
	"encoding/json"
	"fmt"
	"slices"
)

// The built-in values of spec.peers.
const (
	// DefaultMaxDepth is the most calls in one chain when the Moot sets no limit.
	DefaultMaxDepth int32 = 2
	// DefaultMaxCallsPerThread is the most calls one thread may make when the Moot sets no limit.
	DefaultMaxCallsPerThread int32 = 4
	// Bounds of the limits, which the Moot's CRD enforces and the reader repeats, so a hand-made file
	// cannot lift them.
	MinDepth, MaxDepthBound          int32 = 1, 5
	MinCalls, MaxCallsPerThreadBound int32 = 1, 16
)

// FileName is the key the operator writes the policy under, and the file the door reads.
const FileName = "peers.json"

// Policy is spec.peers with every unset field replaced by its built-in value.
type Policy struct {
	// Enabled says whether any call is allowed at all.
	Enabled bool `json:"enabled"`
	// Calls are the listed pairs, caller to the crews it may call.
	Calls map[string][]string `json:"calls"`
	// MaxDepth and MaxCallsPerThread are the limits in force.
	MaxDepth          int32 `json:"maxDepth"`
	MaxCallsPerThread int32 `json:"maxCallsPerThread"`
}

// Default is the policy of a Moot that says nothing: off, with the built-in limits.
func Default() Policy {
	return Policy{Calls: map[string][]string{}, MaxDepth: DefaultMaxDepth, MaxCallsPerThread: DefaultMaxCallsPerThread}
}

// Allows reports whether the policy lets crew from call crew to: it is on and lists the pair.
func (p Policy) Allows(from, to string) bool {
	return p.Enabled && slices.Contains(p.Calls[from], to)
}

// Pairs is how many caller-to-callee pairs the policy lists.
func (p Policy) Pairs() int32 {
	var n int32
	for _, to := range p.Calls {
		n += int32(len(to))
	}
	return n
}

// Marshal is the file the operator writes.
func (p Policy) Marshal() ([]byte, error) { return json.Marshal(p) }

// Parse reads the file the operator wrote. A file that is empty, is not the policy or holds a limit
// outside its bounds is an error, and the reader treats the error as the default policy, which allows
// no call: a mistake closes the door and never opens it.
func Parse(data []byte) (Policy, error) {
	p := Default()
	if len(data) == 0 {
		return p, fmt.Errorf("the peer policy is empty")
	}
	if err := json.Unmarshal(data, &p); err != nil {
		return Default(), fmt.Errorf("the peer policy cannot be read: %w", err)
	}
	if p.Calls == nil {
		p.Calls = map[string][]string{}
	}
	if p.MaxDepth < MinDepth || p.MaxDepth > MaxDepthBound ||
		p.MaxCallsPerThread < MinCalls || p.MaxCallsPerThread > MaxCallsPerThreadBound {
		return Default(), fmt.Errorf("the peer policy holds a limit outside its bounds")
	}
	return p, nil
}
