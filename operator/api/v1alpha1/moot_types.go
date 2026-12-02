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
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// MootName is the one name a Moot may have. A namespace holds at most one Moot, and the API
// server enforces it by refusing every other name, so no webhook is involved.
const MootName = "moot"

// Condition types a Moot reports. Each section of the spec has one; it is Unknown with reason
// MootReasonNotYetWired until the controller acts on that section.
const (
	// MootConditionReady is the summary: the Moot is reconciled and every section it declares
	// is in effect.
	MootConditionReady = "Ready"
	// MootConditionAuthentication reports the door's sign-in and asker rules.
	MootConditionAuthentication = "Authentication"
	// MootConditionStore reports the durable store.
	MootConditionStore = "Store"
	// MootConditionBus reports the namespace's bus account.
	MootConditionBus = "Bus"
)

// MootReasonNotYetWired is the reason of a condition whose section nothing acts on yet.
const MootReasonNotYetWired = "NotYetWired"

// MootCrewLifetimeStanding is the lifetime of a Crew declared by an installer: it is kept until
// someone deletes it. Every Crew is standing today.
const MootCrewLifetimeStanding = "standing"

// MootStoreBackend names where a Moot's durable state lives.
// +kubebuilder:validation:Enum=nats
type MootStoreBackend string

// MootStoreBackendNATS keeps durable state in NATS JetStream: the try-out store.
const MootStoreBackendNATS MootStoreBackend = "nats"

// MootMemoryScope names a scope of memory.
// +kubebuilder:validation:Enum=moot;crew
type MootMemoryScope string

const (
	// MootMemoryScopeMoot is memory every crew of the Moot reads and writes.
	MootMemoryScopeMoot MootMemoryScope = "moot"
	// MootMemoryScopeCrew is a crew's own working memory.
	MootMemoryScopeCrew MootMemoryScope = "crew"
)

// MootSpec declares a namespace's Moot: the durable layer that crews work inside. Every
// section is optional and absent means the built-in defaults, which are what a namespace with
// no Moot runs on. No section is acted on yet; each is reserved for the piece that moves its
// settings off the Crew.
type MootSpec struct {
	// Door is who may ask, for every crew of the namespace. Reserved: today each Crew's own
	// spec.discussion.access still decides.
	// +optional
	Door *MootDoor `json:"door,omitempty"`

	// Memory is what the namespace remembers and for how long. Reserved: today each Crew's own
	// spec.memory and spec.retention still decide.
	// +optional
	Memory *MootMemory `json:"memory,omitempty"`

	// Store is where the namespace's durable state lives. Reserved.
	// +kubebuilder:default={}
	// +optional
	Store *MootStore `json:"store,omitempty"`

	// Bus is the policy of the namespace's NATS account. Reserved.
	// +optional
	Bus *MootBus `json:"bus,omitempty"`

	// Archetype is the consensus archetype crews of the namespace use unless they name their
	// own. Reserved: today a CrewSchedulingPolicy names the archetype.
	// +optional
	Archetype *MootArchetypeRef `json:"archetype,omitempty"`

	// Crews is the policy for the crews that form in the namespace. Reserved for the crew pool
	// and its limits.
	// +optional
	Crews *MootCrews `json:"crews,omitempty"`
}

// MootDoor is the namespace's front door.
type MootDoor struct {
	// Access declares who may call the namespace's gateway, in the form a Crew declares it
	// today (spec.discussion.access), so moving the rule from the Crew to the Moot reshapes
	// nothing.
	// +optional
	Access *DiscussionAccess `json:"access,omitempty"`
}

// MootMemory is the namespace's memory and retention.
type MootMemory struct {
	// Scopes are the scopes of memory kept at the namespace, apart from person memory, which
	// is the personScope opt-in. Unset keeps both.
	// +kubebuilder:validation:MaxItems=2
	// +listType=set
	// +optional
	Scopes []MootMemoryScope `json:"scopes,omitempty"`

	// PersonScope lets the namespace keep facts about the people it talks to. Off unless the
	// installer turns it on: Kubemoot keeps no data about a person by default.
	// +optional
	PersonScope *PersonMemoryScope `json:"personScope,omitempty"`

	// Retention is how long the namespace's data is kept, in the form a Crew declares it
	// today (spec.retention).
	// +optional
	Retention *CrewRetention `json:"retention,omitempty"`
}

// MootStore is the durable store behind the namespace.
type MootStore struct {
	// Backend is the store. nats is the try-out store: short history and recall by shared
	// words. A database backend arrives with its implementation.
	// +kubebuilder:default=nats
	// +optional
	Backend MootStoreBackend `json:"backend,omitempty"`

	// RetainOnDelete keeps the stored data when the Moot is deleted. It is true by default:
	// deleting a Moot, whether by mistake or by a GitOps prune, never erases what the
	// namespace learned. Set it false to delete the data with the Moot.
	// +kubebuilder:default=true
	// +optional
	RetainOnDelete *bool `json:"retainOnDelete,omitempty"`
}

// RetainsOnDelete reports whether the store's data outlives the Moot; unset means it does.
func (s *MootStore) RetainsOnDelete() bool {
	return s == nil || s.RetainOnDelete == nil || *s.RetainOnDelete
}

// MootBus is the namespace's NATS account.
type MootBus struct {
	// StorageCap caps the JetStream storage the namespace's account may use.
	// +optional
	StorageCap *resource.Quantity `json:"storageCap,omitempty"`

	// AccountPolicy is reserved for the rules the account applies to its users. It has no
	// fields yet.
	// +optional
	AccountPolicy *MootBusAccountPolicy `json:"accountPolicy,omitempty"`
}

// MootBusAccountPolicy is reserved. It has no fields yet.
type MootBusAccountPolicy struct{}

// MootArchetypeRef names a MootArchetype, which is cluster scoped.
type MootArchetypeRef struct {
	// Name is the MootArchetype's name.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	Name string `json:"name"`
}

// MootCrews is reserved for the policy over the namespace's crews. It has no fields yet.
type MootCrews struct{}

// MootCrewStatus is one Crew of the namespace.
type MootCrewStatus struct {
	// Name is the Crew's name.
	Name string `json:"name"`

	// Lifetime is how long the Crew lives: standing, kept until someone deletes it. Every
	// Crew is standing today.
	// +kubebuilder:validation:Enum=standing
	Lifetime string `json:"lifetime"`
}

// MootStatus is what Kubemoot observes about the Moot.
type MootStatus struct {
	// ObservedGeneration is the Moot generation the status describes.
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Crews lists the Crews in the namespace, by name.
	// +listType=map
	// +listMapKey=name
	// +optional
	Crews []MootCrewStatus `json:"crews,omitempty"`

	// Conditions are the latest observations: Ready, and one for each section of the spec
	// (Authentication, Store, Bus).
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced
// +kubebuilder:validation:XValidation:rule="self.metadata.name == 'moot'",message="a Moot is named moot: a namespace holds at most one"
// +kubebuilder:printcolumn:name="Store",type=string,JSONPath=`.spec.store.backend`
// +kubebuilder:printcolumn:name="Ready",type=string,JSONPath=`.status.conditions[?(@.type=="Ready")].status`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`

// Moot is a namespace's durable layer: the front door, who may ask, memory, the policy crews
// form under, the archetype and the store. A namespace holds at most one, named moot, which the
// installer creates; a Crew chart never renders it and the operator never creates it. A
// namespace with no Moot runs on built-in defaults.
type Moot struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// +kubebuilder:default={}
	Spec   MootSpec   `json:"spec,omitempty"`
	Status MootStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// MootList contains a list of Moot.
type MootList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Moot `json:"items"`
}

func init() {
	registerTypes(&Moot{}, &MootList{})
}
