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
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// MootArchetypeSpec defines how a Moot coordinates its crews: how a crew asks another crew,
// how a crew asks the Moot for help (seats, sub-crews), and how ephemeral crews are formed,
// retired and promoted. The conduct is markdown, the files beside the archetype's ARCHETYPE.md
// in the operator chart (archetypes/moot/<name>); this spec holds only the meta the operator
// enforces. How a crew's agents coordinate among themselves is a CrewArchetype.
type MootArchetypeSpec struct {
	// Description is the human-readable explanation of this archetype.
	// +optional
	Description string `json:"description,omitempty"`

	// Recruit declares what a crew may ask for (a seat, a sub-crew or either) and how many requests a
	// thread may hold. Absent means a seat and one request. The Moot (spec.crews) says whether help may
	// be formed at all and how much.
	// +optional
	Recruit *ArchetypeRecruit `json:"recruit,omitempty"`
}

// ArchetypeRecruitScope says what the archetype lets the coordinator ask for: one more agent, a sub-crew, or
// either (the coordinator chooses per request).
// +kubebuilder:validation:Enum=agent;crew;both
type ArchetypeRecruitScope string

// RecruitScope says what one recruit request asks for.
// +kubebuilder:validation:Enum=agent;crew
type RecruitScope string

const (
	// RecruitScopeAgent asks for one more agent.
	RecruitScopeAgent RecruitScope = "agent"
	// RecruitScopeCrew asks for a sub-crew.
	RecruitScopeCrew RecruitScope = "crew"
	// ArchetypeRecruitBoth lets the coordinator ask for an agent or a sub-crew, whichever the gap needs.
	ArchetypeRecruitBoth ArchetypeRecruitScope = "both"
)

// ArchetypeRecruit declares what a crew under this archetype may ask for, and how many requests a thread may hold.
type ArchetypeRecruit struct {
	// Scope is what a request may be for: one more agent (a seat), a sub-crew, or either (both). The
	// operator refuses a request for the other. Unset: agent.
	// +kubebuilder:default=agent
	// +optional
	Scope ArchetypeRecruitScope `json:"scope,omitempty"`

	// MaxPerDiscussion is the requests honored per discussion. The operator refuses a request past it.
	// Unset: 1.
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:validation:Maximum=4
	// +kubebuilder:default=1
	// +optional
	MaxPerDiscussion *int32 `json:"maxPerDiscussion,omitempty"`
}

// MootArchetypeStatus reflects validation state and the files the archetype resolved.
type MootArchetypeStatus struct {
	// Valid is true when the archetype is readable.
	// +optional
	Valid bool `json:"valid,omitempty"`

	// Message provides additional status information.
	// +optional
	Message string `json:"message,omitempty"`

	// Files are the behavior files the archetype resolved from the PromptModules labelled with its
	// name, sorted.
	// +optional
	Files []string `json:"files,omitempty"`

	// Conditions represent the latest available observations.
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,shortName=mootarch
// +kubebuilder:printcolumn:name="Scope",type=string,JSONPath=`.spec.recruit.scope`
// +kubebuilder:printcolumn:name="Valid",type=boolean,JSONPath=`.status.valid`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`

// MootArchetype coordinates the communication and lifecycles of a Moot's crews: how a
// crew asks another crew, how a crew asks the Moot for help, how ephemeral crews are formed,
// retired and promoted. Cluster-scoped: one MootArchetype is named by many Moots, through
// Moot.spec.archetype, or is the install's default.
//
// See kubemoot/docs/concepts/archetypes.md.
type MootArchetype struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   MootArchetypeSpec   `json:"spec,omitempty"`
	Status MootArchetypeStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// MootArchetypeList contains a list of MootArchetype.
type MootArchetypeList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []MootArchetype `json:"items"`
}

func init() {
	registerTypes(&MootArchetype{}, &MootArchetypeList{})
}
