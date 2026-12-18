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
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// MootNamespaceLabel is the label the operator puts on the namespace a Moot owns, with the Moot's
// name as its value. It is how the namespace's owner is found and the only thing that lets the
// Moot's deletion delete the namespace: a namespace without it is never deleted by a Moot.
const MootNamespaceLabel = "kubemoot.ai/moot"

// DefaultMootNamespacePattern is the install default of spec.namespacePattern: the namespace is
// the Moot's name.
const DefaultMootNamespacePattern = "*"

// MootNamespaceOrigin says how a Moot came to own its namespace.
// +kubebuilder:validation:Enum=created;adopted;used
type MootNamespaceOrigin string

const (
	// MootNamespaceCreated: the Moot's controller created the namespace.
	MootNamespaceCreated MootNamespaceOrigin = "created"
	// MootNamespaceAdopted: the namespace existed and the Moot opted in with spec.adoptNamespace.
	MootNamespaceAdopted MootNamespaceOrigin = "adopted"
	// MootNamespaceUsed: a default Moot, made for a namespace that has crews, uses the namespace and never
	// deletes it. It carries the Moot's label only, never the managed-by label the deletion gate needs.
	MootNamespaceUsed MootNamespaceOrigin = "used"
)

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
	// ConditionArchetypeResolved reports which archetype a Moot or a Crew runs on: True with reason
	// ArchetypeNamed when it names one that exists, True with reason ArchetypeDefaulted when it names none
	// and the install's default applies (the message recommends naming one), False with reason
	// ArchetypeNotFound when the archetype it resolves to is not installed, and, on a Crew, False with
	// reason ArchetypeNotAllowed when the Moot's allowedCrewArchetypes does not list the one it names.
	ConditionArchetypeResolved = "ArchetypeResolved"

	// ConditionSchedulingPolicyResolved reports which scheduling policy applies to a Crew: True with
	// reason NamedPolicy (spec.schedulingPolicyRef), ArchetypeDefault (the CrewArchetype's scheduling block)
	// or InstallDefault (no per-phase rules); False with reason PolicyNotFound when the named policy does
	// not exist, and then the archetype default or the install default applies.
	ConditionSchedulingPolicyResolved = "SchedulingPolicyResolved"
	// MootConditionNamespaceAvailable reports whether the Moot owns its namespace: True once the
	// namespace is created or adopted, False with the reason when the pattern resolves to a
	// namespace the Moot may not take or to a name that is not a namespace name.
	MootConditionNamespaceAvailable = "NamespaceAvailable"
	// MootConditionPool reports the namespace's crews against spec.crews.limits: True with reason
	// MootReasonWithinLimits, False with reason MootReasonOverLimit and the figures (only while formation is
	// on: with formation off it is True with reason MootReasonFormationOff and the counts). An over-limit
	// Moot is a working Moot that cannot grow, so Ready does not follow it.
	MootConditionPool = "Pool"
	// MootConditionBudget reports the budget window: True with reason MootReasonAvailable (a budget
	// with room) or MootReasonUnmetered (no budget), False with reason MootReasonExhausted and the
	// time the window resets. Ready does not follow it.
	MootConditionBudget = "Budget"
)

// Reasons of the Pool and Budget conditions.
const (
	MootReasonWithinLimits = "WithinLimits"
	MootReasonOverLimit    = "OverLimit"
	// MootReasonFormationOff is the reason of a Pool condition that reports the counts only: formation is
	// off, so the limits gate nothing and a count over them is no refusal.
	MootReasonFormationOff = "FormationOff"
	MootReasonAvailable    = "Available"
	MootReasonUnmetered    = "Unmetered"
	MootReasonExhausted    = "Exhausted"
)

// MootReasonNotYetWired is the reason of a condition whose section nothing acts on yet.
const MootReasonNotYetWired = "NotYetWired"

// MootNamespace is the namespace a Moot owns, from its status. Empty until the operator has
// resolved it, and safe on nil.
func MootNamespace(m *Moot) string {
	if m == nil {
		return ""
	}
	return m.Status.Namespace
}

// MootCrewLifetimeStanding is the lifetime of a Crew declared by an installer: it is kept until
// someone deletes it.
const MootCrewLifetimeStanding = string(CrewLifecycleStanding)

// MootCrewLifetimeEphemeral is the lifetime of a Crew the operator formed for a purpose: it retires
// when it has been idle for its idle window.
const MootCrewLifetimeEphemeral = string(CrewLifecycleEphemeral)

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

// MootNamespaceMetadata is labels and annotations for the namespace a Moot owns.
// +kubebuilder:validation:XValidation:rule="!has(self.labels) || (!('app.kubernetes.io/managed-by' in self.labels) && !('kubemoot.ai/moot' in self.labels))",message="app.kubernetes.io/managed-by and kubemoot.ai/moot are the ownership labels of the namespace: the operator sets them, a Moot cannot"
type MootNamespaceMetadata struct {
	// Labels are put on the namespace.
	// +optional
	Labels map[string]string `json:"labels,omitempty"`
	// Annotations are put on the namespace.
	// +optional
	Annotations map[string]string `json:"annotations,omitempty"`
}

// MootNamespaceMetadataKeys are the keys of namespace metadata the operator applied.
type MootNamespaceMetadataKeys struct {
	// +optional
	Labels []string `json:"labels,omitempty"`
	// +optional
	Annotations []string `json:"annotations,omitempty"`
}

// MootSpec declares a Moot: the durable layer that crews work inside, in the one namespace the
// Moot owns. Every section is optional and absent means the built-in defaults.
// +kubebuilder:validation:XValidation:rule="has(self.namespacePattern) == has(oldSelf.namespacePattern) && (!has(self.namespacePattern) || self.namespacePattern == oldSelf.namespacePattern)",message="namespacePattern is immutable: changing it would move the namespace"
type MootSpec struct {
	// NamespacePattern names the Moot's namespace: exactly one * stands for the Moot's name, so
	// moot-* gives moot-pilot for a Moot named pilot. Unset, the install default applies
	// (KubemootConfig moot.namespacePattern, * unless the installer changed it), so the
	// namespace is the Moot's name. The result must be a valid namespace name. It cannot change
	// once the Moot exists, because that would move the namespace. status.namespace records
	// the namespace it resolved to.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	// +kubebuilder:validation:XValidation:rule="self.matches('^[a-z0-9*-]+$') && self.split('*').size() == 2",message="namespacePattern is lowercase letters, digits and hyphens with exactly one *"
	// +optional
	NamespacePattern string `json:"namespacePattern,omitempty"`

	// NamespaceMetadata is the metadata the operator puts on the namespace the Moot owns, so an install
	// keeps what its namespace needs (a Pod Security level, kubemoot.ai/replicate-secrets) now that the
	// operator makes the namespace. The operator applies it to a namespace it created or adopted and keeps
	// it in sync: a key removed here is removed from the namespace only if the operator applied it, and a
	// key it did not set is never touched. pod-security.kubernetes.io/enforce is baseline unless set here.
	// The two ownership labels cannot be set through it. A default Moot applies nothing but its
	// kubemoot.ai/moot label.
	// +optional
	NamespaceMetadata *MootNamespaceMetadata `json:"namespaceMetadata,omitempty"`

	// AdoptNamespace lets the Moot take over a namespace that already exists and that it did not
	// create. Off by default: a pattern that resolves to an existing namespace is reported
	// (NamespaceAvailable=False) and nothing is taken. An adopted namespace is deleted with the
	// Moot, like one the Moot created, so set it only for a namespace the Moot is meant to own.
	// +optional
	AdoptNamespace bool `json:"adoptNamespace,omitempty"`

	// Door is who may ask, for every crew of the namespace.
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

	// Archetype names the MootArchetype that coordinates the crews of the namespace: how a crew
	// asks another crew, how it asks the Moot for help, how ephemeral crews are formed and retired.
	// Unset means the install's default (the operator chart's archetypes.defaultMoot), and the Moot
	// carries an informational ArchetypeResolved condition that recommends naming one.
	// +optional
	Archetype *MootArchetypeRef `json:"archetype,omitempty"`

	// AllowedCrewArchetypes limits the CrewArchetypes the crews of the namespace may name in
	// spec.archetype. A crew that names another gets a condition and runs on the Moot's default
	// instead: the install's default CrewArchetype when the list allows it, else the first one listed.
	// Absent or empty, a crew may name any.
	// +optional
	// +kubebuilder:validation:MaxItems=32
	// +listType=set
	AllowedCrewArchetypes []string `json:"allowedCrewArchetypes,omitempty"`

	// Crews is the policy for the crews that form in the namespace: the pool of agent templates
	// a formation may recruit from, the limits on count, depth and budget, and whether the Moot
	// may form crews on its own. Absent, the built-in defaults of EffectiveCrews apply: formation
	// off, no template selected, no budget.
	// +optional
	Crews *MootCrews `json:"crews,omitempty"`

	// Peers is the policy for crews that call other crews of the Moot through the door. Absent, no
	// crew may call another: see EffectivePeers.
	// +optional
	Peers *MootPeers `json:"peers,omitempty"`
}

// MootDoor is the namespace's front door: the one discussion gateway that serves every crew of
// the namespace. Who may ask, how callers sign in, what agents are told of the caller and which
// outside accounts a person may connect are set here, once, for the namespace. A Crew can only
// narrow who may ask it (spec.discussion.restrictTo).
// +kubebuilder:validation:XValidation:rule="!has(self.access) || !has(self.access.askers) || !has(self.access.askers.connectedAccount) || (has(self.connectedAccounts) && self.connectedAccounts.exists(a, a.name == self.access.askers.connectedAccount))",message="access.askers.connectedAccount must name an account in connectedAccounts"
type MootDoor struct {
	// Access declares who may call the door, in the form a Crew declared it before the door
	// moved up (spec.discussion.access). Identity is required by default: unset or empty, the
	// door refuses every caller that does not present a verified identity, records the caller
	// as the owner of the conversations they start and shows each caller only their own. To
	// accept callers with no token an installer sets allowAnonymous: true, and the Moot then
	// reports Authentication=False with reason Anonymous.
	// +optional
	Access *DiscussionAccess `json:"access,omitempty"`

	// Identity says what the namespace's agents are told about the caller. Unset, agents are
	// told nothing: the caller's opaque handle reaches tool calls as data and never a prompt.
	// +optional
	Identity *DiscussionIdentity `json:"identity,omitempty"`

	// ConnectedAccounts are the outside services whose accounts a person connects so the
	// namespace's tools act as them. Each name is unique in the Moot, and an MCPServer takes
	// its per-person token from one with registry.callerCredential.account.
	// +kubebuilder:validation:MaxItems=16
	// +listType=map
	// +listMapKey=name
	// +optional
	ConnectedAccounts []ConnectedAccount `json:"connectedAccounts,omitempty"`

	// Network configures who may reach the door when the operator generates network policies.
	// +optional
	Network *CrewNetwork `json:"network,omitempty"`

	// Resources defines resource requirements for the door's pod. Unset uses a small default.
	// +optional
	Resources *corev1.ResourceRequirements `json:"resources,omitempty"`
}

// EffectiveAccess is the access rule the door enforces. It is the one place that decides what
// an unset or empty access means: identity required, no anonymous caller, Kubernetes tokens
// checked. It never returns nil and is safe on a nil receiver, so a namespace with no Moot, a
// Moot with no door and a Moot whose door names access: {} all get the same rule.
func (d *MootDoor) EffectiveAccess() *DiscussionAccess {
	if d == nil || d.Access == nil {
		return &DiscussionAccess{}
	}
	return d.Access
}

// AccessDeclared reports whether the door names an access block at all, so the operator can
// tell an install that relies on the default from one that chose it.
func (d *MootDoor) AccessDeclared() bool { return d != nil && d.Access != nil }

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
}

// MootBus is the namespace's NATS account.
type MootBus struct {
	// StorageCap caps the JetStream storage the namespace's account may use, counting what each
	// stream and bucket may grow to, used or not. Unset means the install's default cap.
	// +optional
	StorageCap *resource.Quantity `json:"storageCap,omitempty"`

	// AccountPolicy is reserved for the rules the account applies to its users. It has no
	// fields yet.
	// +optional
	AccountPolicy *MootBusAccountPolicy `json:"accountPolicy,omitempty"`
}

// MootBusAccountPolicy is reserved. It has no fields yet.
type MootBusAccountPolicy struct{}

// MootBusStatus is the namespace's NATS account.
type MootBusStatus struct {
	// Account is the public key of the namespace's account, the name the server knows it by.
	// +optional
	Account string `json:"account,omitempty"`

	// StorageCap is the JetStream storage the account may use.
	// +optional
	StorageCap *resource.Quantity `json:"storageCap,omitempty"`

	// StorageReserved is what the namespace's streams and buckets may grow to, which the cap counts.
	// +optional
	StorageReserved *resource.Quantity `json:"storageReserved,omitempty"`
}

// MootArchetypeRef names a MootArchetype, which is cluster scoped.
type MootArchetypeRef struct {
	// Name is the MootArchetype's name.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	Name string `json:"name"`
}

// MootCrewStatus is one Crew of the namespace.
type MootCrewStatus struct {
	// Name is the Crew's name.
	Name string `json:"name"`

	// Lifetime is how long the Crew lives: standing, kept until someone deletes it, or
	// ephemeral, retired when idle.
	// +kubebuilder:validation:Enum=standing;ephemeral
	Lifetime string `json:"lifetime"`
}

// MootStatus is what Kubemoot observes about the Moot.
type MootStatus struct {
	// ObservedGeneration is the Moot generation the status describes.
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Namespace is the namespace the Moot owns, the result of the pattern. Empty until the
	// operator has resolved it; once set it is never recomputed.
	// +optional
	Namespace string `json:"namespace,omitempty"`

	// NamespaceOrigin says whether the Moot created the namespace, adopted it on purpose, or
	// only uses it (a default Moot). Only a created or adopted namespace, carrying both ownership
	// labels, is deleted with the Moot.
	// +optional
	NamespaceOrigin MootNamespaceOrigin `json:"namespaceOrigin,omitempty"`

	// AppliedNamespaceMetadata lists the keys of spec.namespaceMetadata (and the Pod Security default) the
	// operator has put on the namespace. Only these keys are removed again when they leave the spec.
	// +optional
	AppliedNamespaceMetadata *MootNamespaceMetadataKeys `json:"appliedNamespaceMetadata,omitempty"`

	// DoorAddress is the in-cluster address of the namespace's door, the base a client appends
	// /api/v1/discussions/<crew> to. Empty until the door's Service exists.
	// +optional
	DoorAddress string `json:"doorAddress,omitempty"`

	// Archetype is the name of the MootArchetype that applies to the Moot: the one spec.archetype
	// names, else the install's default. Empty when that archetype is not installed. The
	// ArchetypeResolved condition says why.
	// +optional
	Archetype string `json:"archetype,omitempty"`

	// Crews lists the Crews in the namespace, by name.
	// +listType=map
	// +listMapKey=name
	// +optional
	Crews []MootCrewStatus `json:"crews,omitempty"`

	// Bus is the namespace's NATS account as the operator signed it.
	// +optional
	Bus *MootBusStatus `json:"bus,omitempty"`

	// Pool counts the namespace's crews and agents against the limits of spec.crews.
	// +optional
	Pool *MootPoolStatus `json:"pool,omitempty"`

	// Peers is spec.peers as the operator observes it: whether calls between crews are on, how many pairs
	// the policy lists and how many name crews the Moot holds.
	// +optional
	Peers *MootPeersStatus `json:"peers,omitempty"`

	// Budget is the budget window as the placement service's meter holds it. The operator writes
	// it from the meter; the placement service never writes status.
	// +optional
	Budget *MootBudgetStatus `json:"budget,omitempty"`

	// Conditions are the latest observations: Ready, and one for each section of the spec
	// (Authentication, Store, Bus).
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster
// +kubebuilder:validation:XValidation:rule="self.metadata.name.matches('^[a-z0-9]([-a-z0-9]*[a-z0-9])?$') && size(self.metadata.name) <= 63",message="a Moot is named like a namespace, a DNS-1123 label: lowercase letters, digits and '-', starting and ending with a letter or digit, at most 63 characters"
// +kubebuilder:validation:XValidation:rule="!has(self.spec.namespacePattern) || (self.spec.namespacePattern.matches('^[a-z0-9*]([-a-z0-9*]*[a-z0-9*])?$') && size(self.spec.namespacePattern) - 1 + size(self.metadata.name) <= 63)",message="the namespace the pattern resolves to must be a valid namespace name: a DNS-1123 label of at most 63 characters (lowercase letters, digits and '-', starting and ending with a letter or digit)"
// +kubebuilder:printcolumn:name="Namespace",type=string,JSONPath=`.status.namespace`
// +kubebuilder:printcolumn:name="Store",type=string,JSONPath=`.spec.store.backend`
// +kubebuilder:printcolumn:name="Ready",type=string,JSONPath=`.status.conditions[?(@.type=="Ready")].status`
// +kubebuilder:printcolumn:name="Archetype",type=string,priority=1,JSONPath=`.status.archetype`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`

// Moot is a project's durable layer: the front door, who may ask, memory, the policy crews form
// under, the archetype and the store. It is cluster scoped and named for the project (pilot). It
// owns exactly one namespace, named from spec.namespacePattern, which the operator creates and
// deletes with the Moot. A crew in a namespace no Moot owns gets a default Moot named after the
// namespace, which adopts it. A crew chart never renders a Moot.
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
