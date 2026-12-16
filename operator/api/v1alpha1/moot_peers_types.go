/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package v1alpha1

import "github.com/kubemoot/kubemoot/operator/pkg/peerpolicy"

// The built-in values of spec.peers: what an unset field means. EffectivePeers is the only place that
// applies them; the values are defined once, in peerpolicy, which the door reads.
const (
	// DefaultPeerMaxDepth is the most calls in one chain of crews calling crews when the Moot sets no limit.
	DefaultPeerMaxDepth = peerpolicy.DefaultMaxDepth
	// DefaultPeerMaxCallsPerThread is the most calls one thread may make when the Moot sets no limit.
	DefaultPeerMaxCallsPerThread = peerpolicy.DefaultMaxCallsPerThread
)

// MootConditionPeers reports spec.peers: True when the policy is off or every listed pair names crews
// the Moot holds, False with reason MootReasonUnresolvedCalls and the names when a pair names a crew
// that is not there. A pair that names a missing crew is never an error: the Moot works and the call is
// refused when it is made. Ready does not follow it.
const MootConditionPeers = "Peers"

// Reasons of the Peers condition.
const (
	// MootReasonPeersOff: spec.peers does not enable calls between crews.
	MootReasonPeersOff = "Off"
	// MootReasonCallsResolved: every listed pair names crews the Moot holds.
	MootReasonCallsResolved = "CallsResolved"
	// MootReasonUnresolvedCalls: a listed pair names a crew the Moot does not hold.
	MootReasonUnresolvedCalls = "UnresolvedCalls"
)

// MootPeers is the policy for crews that call other crews of the Moot. A crew reaches another only
// through the Moot's door, as a tool call, and the door allows a call only when the policy is on and
// lists the pair. Every field is optional; EffectivePeers says what an unset one means.
// +kubebuilder:validation:XValidation:rule="!has(self.enabled) || !self.enabled || (has(self.calls) && size(self.calls) >= 1)",message="enabled needs at least one entry in calls: a Moot that allows peer calls but lists no pair allows none"
type MootPeers struct {
	// Enabled lets crews call other crews. Off by default: with it off, or when it is on and a pair is not
	// listed in calls, the door refuses the call. Changing the policy takes effect on the next call and
	// stops nothing that is running.
	// +kubebuilder:default=false
	// +optional
	Enabled bool `json:"enabled,omitempty"`

	// Calls are the pairs allowed: each entry names a crew and the crews it may call. Nothing is allowed
	// that is not listed here. The same crew is not listed twice as the caller.
	// +kubebuilder:validation:MaxItems=64
	// +listType=map
	// +listMapKey=from
	// +optional
	Calls []MootPeerCall `json:"calls,omitempty"`

	// MaxDepth is the most calls in one chain, counted from the crew a person asked: with 2, A may call
	// B and B may call C, and C may call no one. Unset: 2.
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=5
	// +optional
	MaxDepth *int32 `json:"maxDepth,omitempty"`

	// MaxCallsPerThread is the most calls one thread may make. Unset: 4.
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=16
	// +optional
	MaxCallsPerThread *int32 `json:"maxCallsPerThread,omitempty"`
}

// MootPeerCall allows one crew to call others.
// +kubebuilder:validation:XValidation:rule="self.to.all(t, t != self.from)",message="a crew does not call itself: a call back to the crew that made it is a cycle by definition"
type MootPeerCall struct {
	// From is the calling crew.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	From string `json:"from"`

	// To are the crews From may call.
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=16
	// +listType=set
	To []MootPeerName `json:"to"`
}

// MootPeerName is the name of a crew of the Moot.
// +kubebuilder:validation:MinLength=1
// +kubebuilder:validation:MaxLength=63
// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
type MootPeerName string

// EffectivePeersPolicy is spec.peers with every unset field replaced by its built-in value, in the form the
// door reads.
type EffectivePeersPolicy = peerpolicy.Policy

// EffectivePeers is the policy in force: spec.peers with the built-in value in place of every unset
// field. It is the one place that turns "unset" into a value, so the operator, the door's projection
// and the docs read the same defaults. It never returns nil values to dereference and is safe on a nil
// receiver, so a Moot with no peers section, one with peers: {} and no Moot at all get the same policy:
// no call is allowed.
func (p *MootPeers) EffectivePeers() EffectivePeersPolicy {
	e := peerpolicy.Default()
	if p == nil {
		return e
	}
	e.Enabled = p.Enabled
	for _, c := range p.Calls {
		for _, to := range c.To {
			e.Calls[c.From] = append(e.Calls[c.From], string(to))
		}
	}
	if p.MaxDepth != nil {
		e.MaxDepth = *p.MaxDepth
	}
	if p.MaxCallsPerThread != nil {
		e.MaxCallsPerThread = *p.MaxCallsPerThread
	}
	return e
}

// EffectivePeers is the Moot's policy for crews calling crews, with the built-in values for what it
// leaves unset. Safe on a nil Moot.
func (m *Moot) EffectivePeers() EffectivePeersPolicy {
	if m == nil {
		return (*MootPeers)(nil).EffectivePeers()
	}
	return m.Spec.Peers.EffectivePeers()
}

// MootPeersStatus is what the operator observes about spec.peers.
type MootPeersStatus struct {
	// Enabled is whether the policy allows calls between crews.
	Enabled bool `json:"enabled"`
	// Pairs is how many caller-to-callee pairs the policy lists.
	Pairs int32 `json:"pairs"`
	// Resolved is how many of those pairs name two crews the Moot holds now.
	Resolved int32 `json:"resolved"`
}
