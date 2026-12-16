/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// RecruitmentPhase is where a request for help stands. Every move between phases is a state, never a time window.
// +kubebuilder:validation:Enum=Pending;NeedsApproval;Approved;Seating;Forming;Ready;Asleep;Waking;Retired;Promoted;Refused;Failed
type RecruitmentPhase string

// The phases of a Recruitment.
const (
	// RecruitmentPending: the request was recorded and admission has not answered.
	RecruitmentPending RecruitmentPhase = "Pending"
	// RecruitmentNeedsApproval: admission passed and the approval mode asks a person.
	RecruitmentNeedsApproval RecruitmentPhase = "NeedsApproval"
	// RecruitmentApproved: admitted, and approved when approval was asked.
	RecruitmentApproved RecruitmentPhase = "Approved"
	// RecruitmentSeating: the operator is making the recruits' Agents (scope agent).
	RecruitmentSeating RecruitmentPhase = "Seating"
	// RecruitmentForming: the operator is making the sub-crew (scope crew).
	RecruitmentForming RecruitmentPhase = "Forming"
	// RecruitmentReady: the seat or the sub-crew is made and its agents are Ready.
	RecruitmentReady RecruitmentPhase = "Ready"
	// RecruitmentAsleep: the conversation has no open thread; the recruits are scaled to zero and kept.
	RecruitmentAsleep RecruitmentPhase = "Asleep"
	// RecruitmentWaking: a follow-up woke the recruits and they are not Ready yet.
	RecruitmentWaking RecruitmentPhase = "Waking"
	// RecruitmentRetired: the recruits were written up and deleted. Final.
	RecruitmentRetired RecruitmentPhase = "Retired"
	// RecruitmentPromoted: a person made the recruits standing members of the crew. Final.
	RecruitmentPromoted RecruitmentPhase = "Promoted"
	// RecruitmentRefused: admission or a person said no. Final.
	RecruitmentRefused RecruitmentPhase = "Refused"
	// RecruitmentFailed: the request could not be carried out. Final.
	RecruitmentFailed RecruitmentPhase = "Failed"
)

// IsFinal reports whether the phase can no longer change.
func (p RecruitmentPhase) IsFinal() bool {
	switch p {
	case RecruitmentRetired, RecruitmentPromoted, RecruitmentRefused, RecruitmentFailed:
		return true
	}
	return false
}

// RecruitmentMemory is how much of the Moot's memory an independent sub-crew reads.
// +kubebuilder:validation:Enum=moot;crew-only
type RecruitmentMemory string

const (
	// RecruitmentMemoryMoot: the sub-crew reads Moot-scope memory as any crew of the Moot does. The default.
	RecruitmentMemoryMoot RecruitmentMemory = "moot"
	// RecruitmentMemoryCrewOnly: the sub-crew reads its own crew-scope memory only, for a view the project's
	// facts did not shape.
	RecruitmentMemoryCrewOnly RecruitmentMemory = "crew-only"
)

// RecruitmentDecisionOutcome is what the approver decided.
// +kubebuilder:validation:Enum=approve;decline
type RecruitmentDecisionOutcome string

const (
	// RecruitmentApprove lets the request go ahead.
	RecruitmentApprove RecruitmentDecisionOutcome = "approve"
	// RecruitmentDecline ends the request as Refused.
	RecruitmentDecline RecruitmentDecisionOutcome = "decline"
)

// RecruitmentSpec is the request a coordinator made. It holds ids, a purpose sentence and a digest: never the
// question, the brief or the person. It cannot change.
// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="a Recruitment's spec is the request as it was made and cannot change"
// +kubebuilder:validation:XValidation:rule="self.scope != 'agent' || (has(self.templates) && size(self.templates) > 0 && !has(self.definition))",message="scope agent names one or more templates and no definition"
// +kubebuilder:validation:XValidation:rule="self.scope != 'crew' || (has(self.definition) && !has(self.templates))",message="scope crew names a definition and no templates"
type RecruitmentSpec struct {
	// RequestID is the id of the request on the bus. The names of what the request makes come from it, so a
	// request replayed makes nothing twice.
	// +kubebuilder:validation:Pattern=`^[a-z0-9][a-z0-9-]{7,62}$`
	RequestID string `json:"requestId"`

	// ThreadID is the discussion thread the request serves. The request lives exactly as long as that thread.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=128
	ThreadID string `json:"threadId"`

	// ConversationID is the conversation the thread belongs to. A recruit belongs to the conversation, not to
	// one discussion: it sleeps when the conversation has no open thread and wakes on a follow-up.
	// +kubebuilder:validation:MaxLength=128
	// +optional
	ConversationID string `json:"conversationId,omitempty"`

	// Crew is the crew whose coordinator asked. The Recruitment is owned by it.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	Crew string `json:"crew"`

	// Scope is agent (seat recruits at the table) or crew (brief an independent sub-crew).
	Scope RecruitScope `json:"scope"`

	// Templates are the template Agents a seat copies, by name. Scope agent only.
	// +kubebuilder:validation:MaxItems=4
	// +optional
	Templates []string `json:"templates,omitempty"`

	// Definition is the crew definition a sub-crew is formed from, by name. Scope crew only.
	// +kubebuilder:validation:MaxLength=63
	// +optional
	Definition string `json:"definition,omitempty"`

	// Purpose is one sentence on what the help is for. The ledger keeps only its digest.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=512
	Purpose string `json:"purpose"`

	// RequesterHash is the SHA-256 digest, in hexadecimal, of the person whose question caused the request.
	// The person is never stored.
	// +kubebuilder:validation:Pattern=`^[0-9a-f]{64}$`
	RequesterHash string `json:"requesterHash"`

	// Memory is how much of the Moot's memory an independent sub-crew reads: moot (the default) or crew-only.
	// Scope crew only.
	// +kubebuilder:default=moot
	// +optional
	Memory RecruitmentMemory `json:"memory,omitempty"`
}

// RecruitmentDecision is what the approver decided. It is written once, by the door.
type RecruitmentDecision struct {
	// Outcome is approve or decline.
	Outcome RecruitmentDecisionOutcome `json:"outcome"`

	// ApproverHash is the SHA-256 digest, in hexadecimal, of the person who decided.
	// +kubebuilder:validation:Pattern=`^[0-9a-f]{64}$`
	ApproverHash string `json:"approverHash"`

	// DecidedAt is when the decision was made.
	// +optional
	DecidedAt *metav1.Time `json:"decidedAt,omitempty"`
}

// RecruitmentApproval is who may decide a request that waits for a person. The operator writes it when the request
// reaches NeedsApproval, from the Moot's formation approval then in force, so the door decides from the record and
// a later change of the Moot's mode does not move a request already asked.
type RecruitmentApproval struct {
	// Mode is asker (the person whose digest is spec.requesterHash) or admin (a caller with update on the Moot).
	Mode FormationApproval `json:"mode"`

	// Moot is the name of the Moot whose update right an admin needs.
	// +kubebuilder:validation:MaxLength=253
	Moot string `json:"moot"`
}

// RecruitmentStatus is where the request stands.
// +kubebuilder:validation:XValidation:rule="!has(oldSelf.decision) || (has(self.decision) && self.decision == oldSelf.decision)",message="a decision is made once and cannot change"
type RecruitmentStatus struct {
	// Phase is where the request stands.
	// +optional
	Phase RecruitmentPhase `json:"phase,omitempty"`

	// Reason is the reason admission or the outcome gave: a constant such as Admitted, OverMaxAgents,
	// ThreadSettled.
	// +optional
	Reason string `json:"reason,omitempty"`

	// Message says why, with the figures.
	// +optional
	Message string `json:"message,omitempty"`

	// Agents are the names of the Agents seated (scope agent) or copied into the sub-crew (scope crew).
	// +optional
	Agents []string `json:"agents,omitempty"`

	// Crew is the name of the sub-crew formed. Scope crew only.
	// +optional
	Crew string `json:"crew,omitempty"`

	// Approval says who may decide, set when the request waits for a person.
	// +optional
	Approval *RecruitmentApproval `json:"approval,omitempty"`

	// Decision is the approver's decision, once made.
	// +optional
	Decision *RecruitmentDecision `json:"decision,omitempty"`

	// WakeCount is how often the recruits were woken by a follow-up in their conversation. It is evidence for
	// the person who decides on promotion, never a threshold.
	// +optional
	WakeCount int32 `json:"wakeCount,omitempty"`

	// LastActiveTime is when the recruits last had an open thread. It orders sleeping recruits when the
	// Moot's limits need a slot: the least recently active gives its slot up first. No duration decides anything.
	// +optional
	LastActiveTime *metav1.Time `json:"lastActiveTime,omitempty"`

	// ObservedGeneration is the generation the status was written for.
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:printcolumn:name="Scope",type=string,JSONPath=`.spec.scope`
// +kubebuilder:printcolumn:name="Crew",type=string,JSONPath=`.spec.crew`
// +kubebuilder:printcolumn:name="Phase",type=string,JSONPath=`.status.phase`
// +kubebuilder:printcolumn:name="Reason",type=string,JSONPath=`.status.reason`

// Recruitment is one request of a coordinator for help in a discussion: a seat for recruits at its table, or an
// independent sub-crew briefed through the Moot's door. The operator makes it from the request on the bus and
// carries it out. It is off unless the Moot's spec.crews.formation is enabled.
type Recruitment struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   RecruitmentSpec   `json:"spec"`
	Status RecruitmentStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// RecruitmentList is a list of Recruitment.
type RecruitmentList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Recruitment `json:"items"`
}

func init() {
	registerTypes(&Recruitment{}, &RecruitmentList{})
}
