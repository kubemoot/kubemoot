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

import (
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// The built-in values of spec.crews: what an unset field means. EffectiveCrews is the only place that
// applies them.
const (
	// DefaultMaxCrews is the most crews a Moot holds at once when it sets no limit.
	DefaultMaxCrews int32 = 8
	// DefaultMaxAgentsPerCrew is the most agents a formed crew holds when the Moot sets no limit.
	DefaultMaxAgentsPerCrew int32 = 8
	// DefaultMaxDepth is the longest parent chain of ephemeral crews when the Moot sets no limit.
	DefaultMaxDepth int32 = 2
	// DefaultBudgetWindow is the length of the budget window when the Moot sets none.
	DefaultBudgetWindow = 24 * time.Hour
)

// FormationApproval says who approves each formation of a crew.
// +kubebuilder:validation:Enum=none;asker;admin
type FormationApproval string

const (
	// FormationApprovalNone: nobody approves; a formation that passes the limits goes ahead.
	FormationApprovalNone FormationApproval = "none"
	// FormationApprovalAsker: the person whose question caused the formation approves it.
	FormationApprovalAsker FormationApproval = "asker"
	// FormationApprovalAdmin: a person with update on the Moot approves it.
	FormationApprovalAdmin FormationApproval = "admin"
)

// MootCrews is the policy over the namespace's crews: the pool a formation draws from, the limits
// on it and whether the Moot may form crews at all. Every field is optional; EffectiveCrews says what
// an unset one means.
// +kubebuilder:validation:XValidation:rule="!has(self.limits) || !has(self.limits.budget) || has(self.limits.budget.tokens) || has(self.limits.budget.acceleratorSeconds)",message="a budget needs tokens or acceleratorSeconds; leave budget out for an unmetered Moot"
// +kubebuilder:validation:XValidation:rule="!has(self.formation) || !has(self.formation.enabled) || !self.formation.enabled || (has(self.pool) && has(self.pool.templates))",message="formation.enabled needs pool.templates: a Moot that may form crews but names no template can never form one"
// +kubebuilder:validation:XValidation:rule="!has(self.limits) || !has(self.limits.maxDepth) || self.limits.maxDepth <= 1 || (has(self.formation) && has(self.formation.enabled) && self.formation.enabled)",message="maxDepth above 1 needs formation.enabled: sub-crews exist only where the Moot forms crews"
type MootCrews struct {
	// Pool says which agent templates a formation may recruit from.
	// +optional
	Pool *MootPool `json:"pool,omitempty"`

	// Limits bound the crews of the namespace and the model use they cause.
	// +optional
	Limits *MootLimits `json:"limits,omitempty"`

	// Formation says whether the Moot may form crews on its own, and who approves each one.
	// +optional
	Formation *MootFormation `json:"formation,omitempty"`
}

// MootPool is what a formation may be built from.
type MootPool struct {
	// Templates selects the Agents flagged spec.template: true in the Moot's namespace that may be
	// recruited, by the labels they carry. An empty selector ({}) matches every template; unset
	// matches none.
	// +optional
	Templates *metav1.LabelSelector `json:"templates,omitempty"`
}

// MootLimits are the numbers the Moot holds its crews to. Unset means the default in EffectiveCrews.
type MootLimits struct {
	// MaxCrews is the most crews the Moot holds at once, standing crews counted. It gates the
	// formation of ephemeral crews only: a standing crew is declared by an installer and never refused.
	// Unset: 8.
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:validation:Maximum=256
	// +optional
	MaxCrews *int32 `json:"maxCrews,omitempty"`

	// MaxAgentsPerCrew is the most agents a formed crew may hold. It gates formation and recruits
	// only. Unset: 8.
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=64
	// +optional
	MaxAgentsPerCrew *int32 `json:"maxAgentsPerCrew,omitempty"`

	// MaxDepth is the longest parent chain of ephemeral crews (spec.lifecycle.parent). 1 means the
	// Moot forms crews and no crew forms a sub-crew. Unset: 2.
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=5
	// +optional
	MaxDepth *int32 `json:"maxDepth,omitempty"`

	// Budget is what the namespace's model calls may use per window, counted by the placement
	// service. Unset: unmetered, so nothing is limited and nothing is counted.
	// +optional
	Budget *MootBudget `json:"budget,omitempty"`
}

// MootBudget limits the model use of every crew of the Moot, standing crews included, per window.
// The limit is soft: calls already placed finish, so the overshoot is the calls in flight.
// +kubebuilder:validation:XValidation:rule="!has(self.window) || (duration(self.window) >= duration('1m') && duration(self.window) <= duration('720h'))",message="window is from 1m to 720h"
type MootBudget struct {
	// Window is the length of the budget window: it starts at the first metered call after the last
	// window ended. Unset: 24h.
	// +optional
	Window *metav1.Duration `json:"window,omitempty"`

	// Tokens is the prompt plus completion tokens per window, as the model servers count them. Unset:
	// tokens are not limited.
	// +kubebuilder:validation:Minimum=1
	// +optional
	Tokens *int64 `json:"tokens,omitempty"`

	// AcceleratorSeconds is the call-seconds per window: the seconds of model call time, counted for each
	// call from the time it ran on a server, so concurrent calls each add their own seconds. Unset: not limited.
	// +kubebuilder:validation:Minimum=1
	// +optional
	AcceleratorSeconds *int64 `json:"acceleratorSeconds,omitempty"`
}

// MootFormation says whether the Moot forms crews on its own. It is off unless an installer turns it
// on, and then it forms only from crew definitions that have a fitness baseline.
type MootFormation struct {
	// Enabled lets the Moot form crews on its own. Off by default.
	// +kubebuilder:default=false
	// +optional
	Enabled bool `json:"enabled,omitempty"`

	// Approval is who approves each formation: nobody, the person whose question caused it, or a
	// person with update on the Moot. Unset: asker.
	// +optional
	Approval FormationApproval `json:"approval,omitempty"`
}

// EffectiveCrewsPolicy is spec.crews with every unset field replaced by its built-in value.
type EffectiveCrewsPolicy struct {
	// Templates selects the recruitable templates; nil selects none.
	Templates *metav1.LabelSelector
	// MaxCrews, MaxAgentsPerCrew and MaxDepth are the limits in force.
	MaxCrews, MaxAgentsPerCrew, MaxDepth int32
	// BudgetWindow is the length of the budget window.
	BudgetWindow time.Duration
	// Tokens and AcceleratorSeconds are the budget limits; 0 means not limited.
	Tokens, AcceleratorSeconds int64
	// FormationEnabled says whether the Moot may form crews on its own.
	FormationEnabled bool
	// Approval is who approves each formation.
	Approval FormationApproval
}

// Metered reports whether the policy holds a budget to a number.
func (e EffectiveCrewsPolicy) Metered() bool { return e.Tokens > 0 || e.AcceleratorSeconds > 0 }

// EffectiveCrews is the policy in force: spec.crews with the built-in value in place of every unset
// field. It is the one place that turns "unset" into a value, so the operator, the placement writer
// and the docs read the same defaults. It never returns nil and is safe on a nil receiver, so a Moot
// with no pool, a Moot with crews: {} and no Moot at all get the same policy.
func (c *MootCrews) EffectiveCrews() EffectiveCrewsPolicy {
	e := EffectiveCrewsPolicy{MaxCrews: DefaultMaxCrews, MaxAgentsPerCrew: DefaultMaxAgentsPerCrew,
		MaxDepth: DefaultMaxDepth, BudgetWindow: DefaultBudgetWindow, Approval: FormationApprovalAsker}
	if c == nil {
		return e
	}
	if c.Pool != nil {
		e.Templates = c.Pool.Templates
	}
	if c.Formation != nil {
		e.FormationEnabled = c.Formation.Enabled
		if c.Formation.Approval != "" {
			e.Approval = c.Formation.Approval
		}
	}
	if c.Limits != nil {
		c.Limits.applyTo(&e)
	}
	return e
}

func (l *MootLimits) applyTo(e *EffectiveCrewsPolicy) {
	if l.MaxCrews != nil {
		e.MaxCrews = *l.MaxCrews
	}
	if l.MaxAgentsPerCrew != nil {
		e.MaxAgentsPerCrew = *l.MaxAgentsPerCrew
	}
	if l.MaxDepth != nil {
		e.MaxDepth = *l.MaxDepth
	}
	if b := l.Budget; b != nil {
		if b.Window != nil {
			e.BudgetWindow = b.Window.Duration
		}
		if b.Tokens != nil {
			e.Tokens = *b.Tokens
		}
		if b.AcceleratorSeconds != nil {
			e.AcceleratorSeconds = *b.AcceleratorSeconds
		}
	}
}

// EffectiveCrews is the Moot's policy over its crews, with the built-in values for what it leaves
// unset. Safe on a nil Moot.
func (m *Moot) EffectiveCrews() EffectiveCrewsPolicy {
	if m == nil {
		return (*MootCrews)(nil).EffectiveCrews()
	}
	return m.Spec.Crews.EffectiveCrews()
}

// MootPoolStatus counts the namespace's crews and agents against spec.crews.limits.
type MootPoolStatus struct {
	// Crews is every crew of the namespace now, standing and ephemeral.
	Crews int32 `json:"crews"`
	// EphemeralCrews is the crews of the namespace that are ephemeral.
	EphemeralCrews int32 `json:"ephemeralCrews"`
	// Agents is the namespace's agents that are not templates.
	Agents int32 `json:"agents"`
	// Templates is the agents flagged template that the pool selects.
	Templates int32 `json:"templates"`
	// DeepestChain is the longest parent chain among the ephemeral crews (1 for a crew with no parent).
	DeepestChain int32 `json:"deepestChain"`
	// PodsRemaining is the pods the namespace's ResourceQuota still allows. Unset when no quota covers pods.
	// +optional
	PodsRemaining *int32 `json:"podsRemaining,omitempty"`
}

// MootBudgetStatus is the budget window as the meter holds it.
type MootBudgetStatus struct {
	// WindowStart is when the current window began. Unset until the first metered call.
	// +optional
	WindowStart *metav1.Time `json:"windowStart,omitempty"`
	// WindowEnd is when the current window ends and the figures start again.
	// +optional
	WindowEnd *metav1.Time `json:"windowEnd,omitempty"`
	// TokensUsed is the prompt and completion tokens the model servers reported in this window.
	TokensUsed int64 `json:"tokensUsed"`
	// AcceleratorSecondsUsed is the call-seconds counted in this window.
	AcceleratorSecondsUsed int64 `json:"acceleratorSecondsUsed"`
}
