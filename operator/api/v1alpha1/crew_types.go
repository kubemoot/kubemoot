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
	"crypto/sha256"
	"encoding/hex"

	corev1 "k8s.io/api/core/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// DiscussionConfig configures the crew's place at its namespace's door: the discussion gateway
// that external clients use to start discussions and stream agent signals. Who may ask, how
// callers sign in, and what agents are told of the caller are set once for the namespace, on
// its Moot (spec.door); a crew can only narrow who may ask it.
// +kubebuilder:validation:XValidation:rule="!has(self.access)",message="spec.discussion.access moved to the Moot: set spec.door.access on the namespace's Moot, and narrow one crew with spec.discussion.restrictTo"
// +kubebuilder:validation:XValidation:rule="!has(self.identity)",message="spec.discussion.identity moved to the Moot: set spec.door.identity on the namespace's Moot"
type DiscussionConfig struct {
	// Enabled controls whether the crew is served at its door. Unset means enabled. A crew
	// that is not enabled is not listed by the door and refuses every question.
	// +kubebuilder:default=true
	// +optional
	Enabled *bool `json:"enabled,omitempty"`

	// Resources defines resource requirements for the gateway pod of a crew whose namespace
	// has no Moot. With a Moot, the door's resources are the Moot's spec.door.resources.
	// +optional
	Resources *corev1.ResourceRequirements `json:"resources,omitempty"`

	// RestrictTo narrows who may ask this crew to a subset of the people the Moot's door
	// admits. The door admits a person only when the Moot's rule admits them and this rule
	// does too, so a crew can never widen who may ask. A person the Moot does not admit stays
	// refused whatever this names, and so does an anonymous caller. It applies to people who
	// are not Kubernetes callers: a Kubernetes token is admitted by RBAC on this Crew
	// (get), which an administrator grants for this crew alone. Set exactly one of
	// issuerGroups or connectedAccount.
	// +kubebuilder:validation:XValidation:rule="has(self.issuerGroups) || has(self.connectedAccount)",message="restrictTo narrows by issuerGroups or connectedAccount"
	// +kubebuilder:validation:XValidation:rule="!has(self.kubernetesRBAC) && !has(self.external) && !has(self.anySignedIn)",message="restrictTo supports issuerGroups and connectedAccount only: Kubernetes RBAC is already per crew, and an external policy decision belongs to the Moot's rule"
	// +optional
	RestrictTo *AskerRule `json:"restrictTo,omitempty"`

	// RemovedAccess is the field spec.discussion.access, which moved to the Moot. It is kept
	// in the schema only so that an object that still sets it is refused with a message
	// that says where it went, instead of losing its sign-in rules silently.
	// +kubebuilder:validation:Type=object
	// +kubebuilder:validation:XPreserveUnknownFields
	// +optional
	RemovedAccess *apiextensionsv1.JSON `json:"access,omitempty"`

	// RemovedIdentity is the field spec.discussion.identity, which moved to the Moot. It is
	// refused like RemovedAccess.
	// +kubebuilder:validation:Type=object
	// +kubebuilder:validation:XPreserveUnknownFields
	// +optional
	RemovedIdentity *apiextensionsv1.JSON `json:"identity,omitempty"`
}

// DiscussionIdentity is what a crew lets its agents know of the person asking. An anonymous
// caller has no handle and adds nothing.
type DiscussionIdentity struct {
	// ExposeToAgents puts the caller in each agent's turn context: the opaque handle (the
	// hashed principal id) and, for a Kubernetes caller, the user name as a label. Off by
	// default, so no prompt changes and no name reaches an agent or the bus. The label is only
	// stamped on the question when this is on, and is never stored with the conversation.
	// +kubebuilder:default=false
	// +optional
	ExposeToAgents bool `json:"exposeToAgents,omitempty"`
}

// DiscussionAccess is how a crew's discussion gateway knows who is asking. Verification is on
// whether or not it is set; a caller sends their Kubernetes token, OIDC ID token or service
// token as "Authorization: Bearer".
// A caller needs get on the Crew to use it, and get or list on crews/conversations (the
// ClusterRole kubemoot-conversation-reader) to read other callers' conversations.
// +kubebuilder:validation:XValidation:rule="!has(self.serviceTokens) || size(self.serviceTokens) == 0 || has(self.hashKeySecretRef)",message="serviceTokens needs hashKeySecretRef"
// +kubebuilder:validation:XValidation:rule="!has(self.oidc) || has(self.hashKeySecretRef)",message="oidc needs hashKeySecretRef"
// +kubebuilder:validation:XValidation:rule="!has(self.trustedHops) || size(self.trustedHops) == 0 || has(self.askers)",message="trustedHops needs askers: the rule that decides who may ask"
// +kubebuilder:validation:XValidation:rule="!has(self.askers) || (has(self.trustedHops) && size(self.trustedHops) > 0)",message="askers needs trustedHops: the door that asserts who is asking"
// +kubebuilder:validation:XValidation:rule="!has(self.askers) || has(self.askers.kubernetesRBAC) || has(self.hashKeySecretRef)",message="askers other than kubernetesRBAC need hashKeySecretRef"
// +kubebuilder:validation:XValidation:rule="!has(self.serviceTokens) || size(self.serviceTokens) < 2 || self.serviceTokens.all(t, has(t.audiences) && size(t.audiences) > 0)",message="with more than one serviceTokens entry each needs audiences"
type DiscussionAccess struct {
	// TokenReview makes the gateway check Kubernetes bearer tokens with a TokenReview and
	// a SubjectAccessReview.
	// +kubebuilder:default=true
	// +optional
	TokenReview *bool `json:"tokenReview,omitempty"`

	// AllowAnonymous lets a caller with no token ask as the anonymous caller. A token that is present and not valid is always refused.
	// +kubebuilder:default=false
	// +optional
	AllowAnonymous *bool `json:"allowAnonymous,omitempty"`

	// TokenAudiences are the audiences a token must be bound to, so a token minted for the
	// API server alone is not accepted. Empty accepts the API server's own audience.
	// +optional
	TokenAudiences []string `json:"tokenAudiences,omitempty"`

	// ServiceTokens are services whose acceptance of a person's own bearer token proves who
	// that person is, so a chat app signed in to the service can ask the crew as that person.
	// Empty by default: no service token is accepted. With more than one entry each needs
	// audiences, so a token is only ever tried against the service it was issued for.
	// +kubebuilder:validation:MaxItems=8
	// +listType=map
	// +listMapKey=name
	// +optional
	ServiceTokens []ServiceTokenVerifier `json:"serviceTokens,omitempty"`

	// HashKeySecretRef names the Secret key, in the crew's namespace, that holds the install's
	// hash key. The gateway uses it to turn a person's account id into the opaque principal id
	// the bus carries, the same key in every door (the liaison's chart takes the same Secret).
	// Required while serviceTokens is set; the installer creates the Secret.
	// +optional
	HashKeySecretRef *HashKeySecretRef `json:"hashKeySecretRef,omitempty"`

	// OIDC makes the gateway verify a person's OpenID Connect ID token against one issuer the
	// installer brings (any OIDC provider; Dex is the reference one). The token's issuer,
	// audience, signature and times are checked, and the person is the configured claims. Kubernetes
	// never sees the person: the API server is not asked to trust this issuer, and a crew's own
	// Kubernetes access stays its ServiceAccount. Needs hashKeySecretRef. Unset by default.
	// +optional
	OIDC *OIDCVerifier `json:"oidc,omitempty"`

	// TrustedHops are doors in front of the crew that sign people in themselves, such as the
	// crew liaison with its own sign-in. The gateway accepts the short signed assertion such a
	// door makes of the person asking (user and groups, valid for one minute, for this crew
	// only) and applies askers to that person. Empty by default: no assertion is accepted.
	// +kubebuilder:validation:MaxItems=4
	// +listType=map
	// +listMapKey=name
	// +optional
	TrustedHops []TrustedHop `json:"trustedHops,omitempty"`

	// Askers is the rule that decides which of the people a trusted hop asserts may ask this
	// crew. Required with trustedHops, and only meaningful with it. Every kind but
	// kubernetesRBAC needs hashKeySecretRef, because such a person is named on the bus by a
	// keyed id.
	// +optional
	Askers *AskerRule `json:"askers,omitempty"`
}

// OIDCVerifier is the OpenID Connect issuer a crew's gateway verifies people's ID tokens against.
type OIDCVerifier struct {
	// IssuerURL is the issuer's https URL, exactly as it is in the tokens' iss claim and in the
	// issuer's discovery document.
	// +kubebuilder:validation:Pattern=`^https://[^\s/?#@]+(/[^\s?#]*)?$`
	// +kubebuilder:validation:MaxLength=512
	IssuerURL string `json:"issuerURL"`

	// Audience is the client id a token must have been issued for: its aud claim must hold it.
	// A token for any other client of the same issuer is refused.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=256
	Audience string `json:"audience"`

	// UsernameClaim is the claim that names the person. Choose one that never changes for a
	// person: the person's conversations belong to its value. Empty means sub.
	// +kubebuilder:validation:MaxLength=256
	// +kubebuilder:default=sub
	// +optional
	UsernameClaim string `json:"usernameClaim,omitempty"`

	// GroupsClaim is the claim that lists the person's groups. Empty means none.
	// +kubebuilder:validation:MaxLength=256
	// +optional
	GroupsClaim string `json:"groupsClaim,omitempty"`

	// CABundle is PEM certificates that sign the issuer's TLS certificate, for an issuer with a
	// private certificate authority. The system's roots are trusted as well.
	// +kubebuilder:validation:MaxLength=65536
	// +optional
	CABundle string `json:"caBundle,omitempty"`
}

// TrustedHop is one door whose assertions of who is asking the gateway accepts. The door's
// private key stays with the door; the crew holds only the public half.
type TrustedHop struct {
	// Name is the issuer the door signs as, a DNS label. The liaison signs as "liaison".
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$`
	Name string `json:"name"`

	// PublicKeys are the door's ECDSA P-256 public keys as PEM ("-----BEGIN PUBLIC KEY-----").
	// List the old and the new key while a key rotates.
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=4
	// +kubebuilder:validation:items:MaxLength=512
	// +kubebuilder:validation:items:Pattern=`^-----BEGIN PUBLIC KEY-----`
	PublicKeys []string `json:"publicKeys"`
}

// HashKeySecretRef is a key of a Secret in the crew's namespace.
type HashKeySecretRef struct {
	// Name is the Secret's name.
	// +kubebuilder:validation:MinLength=1
	Name string `json:"name"`

	// Key is the key in the Secret that holds the hash key.
	// +kubebuilder:default=hash-key
	// +optional
	Key string `json:"key,omitempty"`
}

// ServiceTokenVerifier is one service that vouches for a person by accepting their own
// bearer token. The gateway tries the token against VerifyURL and reads the person's id from
// the token's payload; it never reads an identity from anything the caller says.
// +kubebuilder:validation:XValidation:rule="self.authorize != 'Subjects' || (has(self.subjects) && size(self.subjects) > 0)",message="authorize Subjects needs at least one subject"
// +kubebuilder:validation:XValidation:rule="self.authorize == 'Subjects' || !has(self.subjects) || size(self.subjects) == 0",message="subjects are only used with authorize Subjects"
type ServiceTokenVerifier struct {
	// Name is the issuer of the people this service vouches for, a DNS label. It appears in
	// the principal, so it cannot change without changing every person's id.
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$`
	// +kubebuilder:validation:XValidation:rule="self != 'kubernetes' && self != 'oidc'",message="kubernetes and oidc are the issuers of Kubernetes tokens and OIDC tokens"
	Name string `json:"name"`

	// VerifyURL is the service endpoint the token is tried against. https only.
	// +kubebuilder:validation:Pattern=`^https://[^\s/]+(/\S*)?$`
	VerifyURL string `json:"verifyURL"`

	// VerifyMethod is how the token is tried: McpInitialize posts an MCP initialize request.
	// +kubebuilder:validation:Enum=McpInitialize
	// +kubebuilder:default=McpInitialize
	// +optional
	VerifyMethod string `json:"verifyMethod,omitempty"`

	// SubjectClaim is the dotted path in the token's payload that names the person,
	// for example upstream_claims.sub.
	// +kubebuilder:validation:Pattern=`^[A-Za-z0-9_]+(\.[A-Za-z0-9_]+)*$`
	// +kubebuilder:validation:MaxLength=256
	SubjectClaim string `json:"subjectClaim"`

	// Audiences, when set, are the values the token's aud must have one of.
	// +kubebuilder:validation:MaxItems=16
	// +optional
	Audiences []string `json:"audiences,omitempty"`

	// MaxCacheSeconds bounds how long an accepted token is remembered, never beyond its own
	// expiry. Empty means 300.
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=900
	// +kubebuilder:default=300
	// +optional
	MaxCacheSeconds int32 `json:"maxCacheSeconds,omitempty"`

	// PassToTools lets the gateway keep the accepted token in memory for the turn, so a tool
	// server registered with callerCredential Required can call the service as the person.
	// +kubebuilder:default=false
	// +optional
	PassToTools bool `json:"passToTools,omitempty"`

	// Authorize says who the crew accepts: AnyAccepted lets every person the service accepts
	// use the crew, Subjects only the listed ones.
	// +kubebuilder:validation:Enum=AnyAccepted;Subjects
	// +kubebuilder:default=AnyAccepted
	// +optional
	Authorize string `json:"authorize,omitempty"`

	// Subjects are the raw account ids allowed when authorize is Subjects.
	// +kubebuilder:validation:MaxItems=256
	// +optional
	Subjects []string `json:"subjects,omitempty"`
}

// TokenReviewEnabled reports whether Kubernetes tokens are checked: on unless set off.
func (a *DiscussionAccess) TokenReviewEnabled() bool { return a.TokenReview == nil || *a.TokenReview }

// AnonymousAllowed reports whether a caller with no token is accepted: off unless set on.
func (a *DiscussionAccess) AnonymousAllowed() bool {
	return a.AllowAnonymous != nil && *a.AllowAnonymous
}

// CrewArchetypeRef names a CrewArchetype, which is cluster scoped.
type CrewArchetypeRef struct {
	// Name is the CrewArchetype's name.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	Name string `json:"name"`
}

// CrewSpec defines the desired state of Crew
// +kubebuilder:validation:XValidation:rule="!has(self.connectedAccounts)",message="spec.connectedAccounts moved to the Moot: set spec.door.connectedAccounts on the namespace's Moot"
// +kubebuilder:validation:XValidation:rule="!has(self.network)",message="spec.network moved to the Moot: set spec.door.network on the namespace's Moot"
// +kubebuilder:validation:XValidation:rule="(has(self.lifecycle) && self.lifecycle.mode == 'ephemeral') == (has(oldSelf.lifecycle) && oldSelf.lifecycle.mode == 'ephemeral')",message="spec.lifecycle.mode cannot change: a standing crew never becomes ephemeral, and an ephemeral crew is never kept by editing it"
// +kubebuilder:validation:XValidation:rule="!(has(self.lifecycle) && self.lifecycle.mode == 'ephemeral') || has(self.purpose)",message="an ephemeral crew has a purpose: the ledger records why it was formed"
type CrewSpec struct {
	// Description is a human-readable description of the crew's purpose
	// +optional
	Description string `json:"description,omitempty"`

	// Archetype names the CrewArchetype that coordinates the crew's agents: the discussion among
	// them, their roles and their craft. Unset means the install's default (the operator chart's
	// archetypes.defaultCrew), and the crew carries an informational ArchetypeResolved condition that
	// recommends naming one. A Moot that lists allowedCrewArchetypes and does not list this one gets
	// the Moot's default instead, and the condition says so.
	// +optional
	Archetype *CrewArchetypeRef `json:"archetype,omitempty"`

	// SchedulingPolicyRef names the CrewSchedulingPolicy, in the crew's namespace, whose rules
	// place the crew's model calls; any number of crews may name the same policy. Unset, the
	// scheduling block of the crew's CrewArchetype applies, else the install's default (no
	// per-phase rules). A name that matches no policy falls back the same way, and the
	// SchedulingPolicyResolved condition says so.
	// +kubebuilder:validation:MaxLength=253
	// +optional
	SchedulingPolicyRef string `json:"schedulingPolicyRef,omitempty"`

	// Purpose is why the crew exists, in a sentence. The operator sets it when it forms an
	// ephemeral crew, and an ephemeral crew needs one. The ledger keeps only its digest.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=512
	// +optional
	Purpose string `json:"purpose,omitempty"`

	// Lifecycle says how long the crew lives. Absent, the crew is standing: kept until
	// someone deletes it.
	// +optional
	Lifecycle *CrewLifecycle `json:"lifecycle,omitempty"`

	// Discussion configures the crew's discussion gateway
	// +optional
	Discussion *DiscussionConfig `json:"discussion,omitempty"`

	// Memory configures the crew's working memory — facts the crew learns at
	// runtime (e.g. discovered label/topology mappings) and recalls later.
	// +optional
	Memory *CrewMemoryConfig `json:"memory,omitempty"`

	// Retention declares how long the crew's data is kept in NATS: conversations, working
	// memory and the crew's other messages. The operator removes what has expired on the
	// declared schedule. Unset fields take the defaults on this schema.
	// +kubebuilder:default={}
	// +optional
	Retention *CrewRetention `json:"retention,omitempty"`

	// RemovedNetwork is the field spec.network, which moved to the Moot (spec.door.network).
	// It is refused, like spec.discussion.access.
	// +kubebuilder:validation:Type=object
	// +kubebuilder:validation:XPreserveUnknownFields
	// +optional
	RemovedNetwork *apiextensionsv1.JSON `json:"network,omitempty"`

	// Workspace declares the default workspace access of the crew's agents. An Agent's own
	// workspace.access overrides it.
	// +optional
	Workspace *CrewWorkspace `json:"workspace,omitempty"`

	// Claims declares how the crew's agents back what they say. Unset, or sourced false, the
	// crew works as it always has: no prompt, message or reading changes.
	// +optional
	Claims *CrewClaims `json:"claims,omitempty"`

	// DefaultTimeZone is the IANA time zone (such as America/New_York) in which the crew
	// states today's date when the asker's client sent no zone. Without it the crew uses UTC.
	// A name that is not in the IANA time zone database is ignored at runtime.
	// +kubebuilder:validation:MaxLength=64
	// +optional
	DefaultTimeZone string `json:"defaultTimeZone,omitempty"`

	// RemovedConnectedAccounts is the field spec.connectedAccounts, which moved to the Moot
	// (spec.door.connectedAccounts). It is refused, like spec.discussion.access.
	// +kubebuilder:validation:items:Type=object
	// +kubebuilder:validation:items:XPreserveUnknownFields
	// +optional
	RemovedConnectedAccounts []apiextensionsv1.JSON `json:"connectedAccounts,omitempty"`
}

// CrewLifecycleMode is how long a crew lives.
// +kubebuilder:validation:Enum=standing;ephemeral
type CrewLifecycleMode string

const (
	// CrewLifecycleStanding is a crew kept until someone deletes it. It is the default.
	CrewLifecycleStanding CrewLifecycleMode = "standing"
	// CrewLifecycleEphemeral is a crew the operator forms for a purpose and retires, by writing up
	// and deleting it, once it has been idle for its idle window.
	CrewLifecycleEphemeral CrewLifecycleMode = "ephemeral"
)

// CrewLifecycle is how long a crew lives and what it leaves behind. The only ending of an
// ephemeral crew is discard: its write-up, then the crew's deletion.
// +kubebuilder:validation:XValidation:rule="!has(self.idleWindow) || self.mode == 'ephemeral'",message="idleWindow applies to an ephemeral crew only"
// +kubebuilder:validation:XValidation:rule="!has(self.formerHash) || self.mode == 'ephemeral'",message="formerHash applies to an ephemeral crew only"
// +kubebuilder:validation:XValidation:rule="!has(self.parent) || self.mode == 'ephemeral'",message="parent applies to an ephemeral crew only"
type CrewLifecycle struct {
	// Mode is standing (the default) or ephemeral. It cannot change after the crew is made.
	// +kubebuilder:default=standing
	// +optional
	Mode CrewLifecycleMode `json:"mode,omitempty"`

	// IdleWindow is how long an ephemeral crew has no open discussion thread and its last turn
	// settled before it retires. Unset, the operator's default applies (15 minutes).
	// +optional
	IdleWindow *metav1.Duration `json:"idleWindow,omitempty"`

	// Parent is the crew that formed this one as a sub-crew, in the same namespace. The parent
	// owns the sub-crew, so the sub-crew goes when its parent does.
	// +kubebuilder:validation:MaxLength=63
	// +optional
	Parent string `json:"parent,omitempty"`

	// FormerHash is the SHA-256 digest, in hexadecimal, of the principal that asked for the crew.
	// The operator sets it when it forms the crew. The principal itself is never stored.
	// +kubebuilder:validation:Pattern=`^[0-9a-f]{64}$`
	// +optional
	FormerHash string `json:"formerHash,omitempty"`
}

// IsEphemeral reports whether the crew is ephemeral. Safe on nil: a crew with no lifecycle is standing.
func (c *Crew) IsEphemeral() bool {
	return c != nil && c.Spec.Lifecycle != nil && c.Spec.Lifecycle.Mode == CrewLifecycleEphemeral
}

// LifecycleMode is the crew's mode: standing unless it declares otherwise.
func (c *Crew) LifecycleMode() CrewLifecycleMode {
	if c.IsEphemeral() {
		return CrewLifecycleEphemeral
	}
	return CrewLifecycleStanding
}

// Digest is the SHA-256 of a text in hexadecimal: the one hash of what the ledger keeps of a crew, its
// former and its purpose.
func Digest(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// HashFormer is the digest of a principal that goes into spec.lifecycle.formerHash and the ledger.
func HashFormer(principal string) string { return Digest(principal) }

// CrewClaims is the crew's setting for claims that point to their sources.
type CrewClaims struct {
	// Sourced turns on claims that point to their sources. Each factual claim in an agent's
	// finding names what backs it: a stored-result key of the agent's own calls in the thread, or
	// the label of a document it was given. Code checks every name before the reviewers and the
	// synthesis read the claim, and marks a claim with no name, or with one that does not
	// resolve, as unsupported; it is never dropped. Off by default.
	// +kubebuilder:default=false
	// +optional
	Sourced bool `json:"sourced,omitempty"`
}

// CrewMemoryConfig governs a crew's working-memory storage, injection, and GC.
// (Distinct from the Agent's MemoryConfig, which is per-agent conversation
// memory.) Storage is cheap (NATS KV); injection into agent context is
// expensive (tokens + tool-calling degradation) — hence separate, generous
// storage caps vs a small injection limit. Defaults suit a typical crew.
type CrewMemoryConfig struct {
	// Enabled turns crew working memory on. When false, agents neither recall
	// nor persist facts. Pointer so an explicit false is distinguishable from
	// unset (a plain bool + omitempty drops false and can't disable).
	// +kubebuilder:default=true
	// +optional
	Enabled *bool `json:"enabled,omitempty"`

	// MaxFacts is the per-crew storage cap. On write, least-recently-used facts
	// are evicted above this. Generous — facts are tiny and memory is cheap.
	// +kubebuilder:default=5000
	// +kubebuilder:validation:Minimum=1
	// +optional
	MaxFacts int32 `json:"maxFacts,omitempty"`

	// TTLDays is deprecated: set retention.memory.purgeUnused instead. When set, it
	// overrides that value: a fact not used within this many days is removed.
	// +kubebuilder:validation:Minimum=1
	// +optional
	TTLDays int32 `json:"ttlDays,omitempty"`

	// InjectLimit caps how many facts are injected into an agent's context per
	// query. Small and SEPARATE from MaxFacts — large context degrades
	// tool-calling. Only domain+query-relevant facts are injected, up to this.
	// +kubebuilder:default=8
	// +kubebuilder:validation:Minimum=0
	// +optional
	InjectLimit int32 `json:"injectLimit,omitempty"`

	// VerifyOnAdd vets a new fact against existing memory before storing —
	// skips duplicates and supersedes conflicts (same-key) rather than blindly
	// accumulating. When false, REMEMBER writes straight through. Pointer so an
	// explicit false is distinguishable from unset.
	// +kubebuilder:default=true
	// +optional
	VerifyOnAdd *bool `json:"verifyOnAdd,omitempty"`

	// PersonScope lets the crew keep facts about the people it talks to (their
	// preferences, projects, how they like answers), apart from the crew's own facts about
	// the cluster and the domain. Off unless the installer turns it on: Kubemoot keeps no
	// data about a person by default.
	// +optional
	PersonScope *PersonMemoryScope `json:"personScope,omitempty"`
}

// PersonMemoryScope is the installer's choice to keep facts about people. A fact about a
// person is kept only while this is enabled, only for a turn whose person a door verified,
// and is recalled only into that person's own turns. Turning it off deletes every person's
// facts on the next reconcile.
type PersonMemoryScope struct {
	// Enabled turns person memory on. False or absent keeps nothing about a person, and
	// removes what was kept.
	// +kubebuilder:default=false
	// +optional
	Enabled bool `json:"enabled,omitempty"`

	// Retention is how long a fact about a person is kept after it was last written. A fact
	// written again keeps its place for another window. It is a finite duration of at most 5y.
	// +kubebuilder:default="30d"
	// +kubebuilder:validation:XValidation:rule="self != 'never'",message="person memory is kept for a finite time"
	// +optional
	Retention RetentionDuration `json:"retention,omitempty"`
}

// RetentionDuration is how long data is kept, written as in Prometheus' retention: a
// number and a unit (s, m, h, d, w, y), several combined from the largest unit down
// (1y6w, 90d, 36h), or never.
// +kubebuilder:validation:Pattern=`^(never|([1-9][0-9]*y)?([1-9][0-9]*w)?([1-9][0-9]*d)?([1-9][0-9]*h)?([1-9][0-9]*m)?([1-9][0-9]*s)?)$`
// +kubebuilder:validation:MinLength=2
type RetentionDuration string

// CrewRetention is how long a crew's NATS data is kept and when the operator removes
// what has expired. Retention is only as fine as the schedule: a duration shorter than
// the interval between runs is removed at the next run, not when it expires.
type CrewRetention struct {
	// Schedule is when the cleanup runs, in UTC: a cron expression of five fields, or @hourly,
	// @daily, @weekly, @monthly, @yearly. The operator reports a duration finer than the
	// interval between runs.
	// +kubebuilder:default="@daily"
	// +optional
	Schedule string `json:"schedule,omitempty"`

	// PurgeUnused removes anything with no activity (written or recalled) for this long.
	// It applies to conversations (their last turn is their activity) and to memory,
	// unless memory sets its own.
	// +kubebuilder:default="90d"
	// +optional
	PurgeUnused RetentionDuration `json:"purgeUnused,omitempty"`

	// Conversations governs the earlier turns the crew keeps for follow-up questions.
	// +kubebuilder:default={}
	// +optional
	Conversations *ConversationRetention `json:"conversations,omitempty"`

	// Memory governs the facts the crew learns.
	// +kubebuilder:default={}
	// +optional
	Memory *MemoryRetention `json:"memory,omitempty"`

	// Other governs the crew's remaining NATS data: its discussion messages and the
	// coordinators' logs. These streams also keep the size and age limits the install
	// sets on them, so this can only shorten what the streams keep.
	// +optional
	Other *OtherRetention `json:"other,omitempty"`
}

// ConversationRetention rotates conversations first in, first out.
type ConversationRetention struct {
	// Window is how long a conversation is kept after its last turn; the oldest go first.
	// never is not accepted: conversations are people's data and always age out.
	// +kubebuilder:default="30d"
	// +optional
	Window RetentionDuration `json:"window,omitempty"`
}

// MemoryRetention sets how long an unused fact is kept.
type MemoryRetention struct {
	// PurgeUnused removes a fact not written or recalled for this long. never keeps
	// every fact until it is superseded, invalidated, evicted by the size cap, or deleted.
	// Unset takes the crew-wide purgeUnused.
	// +optional
	PurgeUnused RetentionDuration `json:"purgeUnused,omitempty"`
}

// OtherRetention sets the window for the crew's other NATS data.
type OtherRetention struct {
	// Window is how long a message of the crew is kept. Unset leaves the streams' own limits.
	// never is not accepted.
	// +optional
	Window RetentionDuration `json:"window,omitempty"`
}

// RetentionRemoved counts what one cleanup run removed, by kind of data.
type RetentionRemoved struct {
	Conversations int32 `json:"conversations"`
	Memory        int32 `json:"memory"`
	Other         int32 `json:"other"`
}

// RetentionStatus reports the crew's last cleanup run.
type RetentionStatus struct {
	// LastRunTime is when the last cleanup run finished.
	// +optional
	LastRunTime *metav1.Time `json:"lastRunTime,omitempty"`

	// Removed counts what the last run removed.
	// +optional
	Removed RetentionRemoved `json:"removed,omitempty"`

	// Error is why the last run did not finish, empty when it did.
	// +optional
	Error string `json:"error,omitempty"`
}

// CrewStatus defines the observed state of Crew
type CrewStatus struct {
	// Phase is the crew lifecycle: Pending while the coordinator is not yet running,
	// Ready when the crew is reconciled and a model can run its agents, WaitingForCapacity
	// when the crew is reconciled but no model in the cluster catalog can run its
	// coordinator (or any specialist) now, and Error when a reconcile step failed.
	Phase string `json:"phase,omitempty"`

	// Ready mirrors the Ready condition: the crew is reconciled as declared (its agents,
	// gateways and policies exist as specified). It stays true while the crew waits for
	// capacity; the CapacityAvailable condition and the WaitingForCapacity phase say that
	// the crew cannot answer yet.
	Ready bool `json:"ready,omitempty"`

	// ObservedGeneration is the Crew generation the status describes.
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// DiscussionEndpoint is the HTTP endpoint for the discussion gateway
	// Clients POST here to start discussions and GET SSE streams
	// +optional
	DiscussionEndpoint string `json:"discussionEndpoint,omitempty"`

	// CoordinatorRef is the name of the coordinator Agent for this crew
	// +optional
	CoordinatorRef string `json:"coordinatorRef,omitempty"`

	// AgentCount is the number of agents that belong to this crew
	AgentCount int32 `json:"agentCount,omitempty"`

	// Message provides additional status information
	Message string `json:"message,omitempty"`

	// Archetype is the name of the CrewArchetype that applies to the crew: the one spec.archetype
	// names, or the Moot's default when it names none or names one the Moot does not allow. Empty
	// when that archetype is not installed. The ArchetypeResolved condition says why.
	// +optional
	Archetype string `json:"archetype,omitempty"`

	// Conditions represent the latest available observations: Ready (reconciled as
	// declared) and CapacityAvailable (a model in the cluster catalog can run the
	// crew's agents now).
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// Retention reports the crew's last retention cleanup.
	// +optional
	Retention *RetentionStatus `json:"retention,omitempty"`

	// Revisions records the crew's deployments, newest first, capped at 10.
	// The operator appends an entry when the Crew's revision annotation,
	// deployed-at annotation, or crew-version label changes.
	// +optional
	// +kubebuilder:validation:MaxItems=10
	Revisions []CrewRevision `json:"revisions,omitempty"`

	// Agents lists the crew's agents with what the operator observed of each. An agent
	// that has reported nothing is listed by name alone.
	// +optional
	// +listType=map
	// +listMapKey=name
	Agents []CrewAgentStatus `json:"agents,omitempty"`

	// Context sums the context sizes of the agents that reported them. It is absent
	// while no agent has reported.
	// +optional
	Context *CrewContextStatus `json:"context,omitempty"`

	// LastActivityTime is when the crew's last discussion thread settled, as the operator saw it
	// on the bus. Only an ephemeral crew records it: it is the start of the idle window.
	// +optional
	LastActivityTime *metav1.Time `json:"lastActivityTime,omitempty"`

	// OpenThreads are the discussion threads the crew has started and not yet closed. An ephemeral
	// crew with one is not idle, until the thread is older than the operator's maximum thread age.
	// +kubebuilder:validation:MaxItems=256
	// +listType=map
	// +listMapKey=id
	// +optional
	OpenThreads []OpenThread `json:"openThreads,omitempty"`

	// OpenThreadsOverflow counts the threads started while OpenThreads was full. While it is above zero
	// the crew is busy, so a crew with more open threads than the list holds never looks idle.
	// +optional
	OpenThreadsOverflow int32 `json:"openThreadsOverflow,omitempty"`

	// Retirement is the retirement of an ephemeral crew in progress: the write-up request and its
	// answer. Absent while the crew works.
	// +optional
	Retirement *CrewRetirementStatus `json:"retirement,omitempty"`
}

// OpenThread is a discussion thread that has started and not closed.
type OpenThread struct {
	// ID is the thread id.
	ID string `json:"id"`
	// Since is when the operator saw the thread open.
	Since metav1.Time `json:"since"`
}

// The outcomes of a retirement.
const (
	// CrewOutcomeWriteup: the crew wrote up before it retired.
	CrewOutcomeWriteup = "writeup"
	// CrewOutcomeNoWriteup: the crew retired without a write-up. It is a failure signal the ledger keeps.
	CrewOutcomeNoWriteup = "no-writeup"
)

// CrewRetirementStatus is where an ephemeral crew's retirement stands.
type CrewRetirementStatus struct {
	// ThreadID is the discussion thread the operator opened on the crew's coordinator channel to
	// ask for the write-up.
	ThreadID string `json:"threadId"`

	// RequestedAt is when the operator asked.
	RequestedAt metav1.Time `json:"requestedAt"`

	// WrittenUpAt is when the crew's coordinator answered the request with its synthesis.
	// +optional
	WrittenUpAt *metav1.Time `json:"writtenUpAt,omitempty"`

	// ClosedAt is when the request's thread closed, with or without an answer.
	// +optional
	ClosedAt *metav1.Time `json:"closedAt,omitempty"`

	// LedgerRecordedAt is when the ledger entry was written. The crew is deleted after it.
	// +optional
	LedgerRecordedAt *metav1.Time `json:"ledgerRecordedAt,omitempty"`

	// Outcome is writeup or no-writeup, set when the retirement ends.
	// +kubebuilder:validation:Enum=writeup;no-writeup
	// +optional
	Outcome string `json:"outcome,omitempty"`
}

// CrewAgentStatus is what the operator observed of one agent of the crew.
type CrewAgentStatus struct {
	// Name is the Agent's name.
	Name string `json:"name"`

	// Context is what the agent's context costs, as the agent reported it in its
	// heartbeat. It is absent for an agent that has not reported (a zero is never
	// claimed as observed), including one whose heartbeat has expired.
	// +optional
	Context *AgentContextStatus `json:"context,omitempty"`
}

// AgentContextStatus is what an agent measured of the context it sends to its model.
// Characters measure the text exactly; prompt tokens come only from the figure the
// model server returned with a call (usage.prompt_tokens) and are never estimated.
type AgentContextStatus struct {
	// PromptChars is the length in characters of the system prompt the agent sends,
	// all its PromptModules as rendered.
	PromptChars int64 `json:"promptChars"`

	// ToolChars is the length in characters of the tool definitions the agent sends
	// with a call: each tool's name, description and JSON schema, serialized.
	ToolChars int64 `json:"toolChars"`

	// Tools is the number of tool definitions ToolChars counts.
	Tools int64 `json:"tools"`

	// Models holds the prompt tokens each model's server counted for the agent's
	// calls. A model whose server returned no usage is absent.
	// +optional
	// +listType=map
	// +listMapKey=name
	Models []ModelContextStatus `json:"models,omitempty"`
}

// ModelContextStatus is the prompt tokens one model's server counted for an agent.
type ModelContextStatus struct {
	// Name is the model the agent called.
	Name string `json:"name"`

	// LastPromptTokens is the server's count for the agent's latest call.
	LastPromptTokens int64 `json:"lastPromptTokens"`

	// AvgPromptTokens is the mean of the server's counts over the agent's recent calls.
	AvgPromptTokens int64 `json:"avgPromptTokens"`

	// Samples is the number of calls AvgPromptTokens is the mean of.
	Samples int64 `json:"samples"`
}

// CrewContextStatus is the crew's context size: the sums over the agents that reported.
type CrewContextStatus struct {
	// PromptChars is the sum of the reporting agents' system prompt characters.
	PromptChars int64 `json:"promptChars"`

	// ToolChars is the sum of the reporting agents' tool definition characters.
	ToolChars int64 `json:"toolChars"`

	// ReportingAgents is how many agents the sums cover; the crew's other agents have
	// not reported.
	ReportingAgents int32 `json:"reportingAgents"`
}

// CrewRevision is one observed deployment of a Crew. Revision, Source, Owner,
// Channel and DeployedAt come from the crewforge.kubemoot.ai/* annotations a
// CrewForge deploy stamps; CrewVersion comes from the kubemoot.ai/crew-version
// label a chart deploy stamps.
type CrewRevision struct {
	// Revision is the git short hash of the crew source, optionally suffixed "-dirty"
	// +optional
	Revision string `json:"revision,omitempty"`

	// Source is the crew source location as repo//path
	// +optional
	Source string `json:"source,omitempty"`

	// Owner is the email of the developer who deployed the crew
	// +optional
	Owner string `json:"owner,omitempty"`

	// Channel is how the crew was deployed (helm, bundle, flux)
	// +optional
	Channel string `json:"channel,omitempty"`

	// CrewVersion is the crew chart version from the kubemoot.ai/crew-version label
	// +optional
	CrewVersion string `json:"crewVersion,omitempty"`

	// DeployedAt is the RFC3339 deploy time the deployer stamped
	// +optional
	DeployedAt string `json:"deployedAt,omitempty"`

	// ObservedAt is when the operator first observed this revision
	ObservedAt metav1.Time `json:"observedAt"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:shortName=crew
// +kubebuilder:printcolumn:name="Ready",type=boolean,JSONPath=`.status.ready`
// +kubebuilder:printcolumn:name="Phase",type=string,JSONPath=`.status.phase`
// +kubebuilder:printcolumn:name="Capacity",type=string,JSONPath=`.status.conditions[?(@.type=="CapacityAvailable")].status`
// +kubebuilder:printcolumn:name="Coordinator",type=string,JSONPath=`.status.coordinatorRef`
// +kubebuilder:printcolumn:name="Agents",type=integer,JSONPath=`.status.agentCount`
// +kubebuilder:printcolumn:name="Discussion",type=string,JSONPath=`.status.discussionEndpoint`
// +kubebuilder:printcolumn:name="Archetype",type=string,priority=1,JSONPath=`.status.archetype`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`

// Crew is the Schema for the crews API
// A Crew groups a coordinator and tooler agents into a named team.
// It optionally deploys a discussion gateway as the crew's HTTP entry point
// for external clients (CrewForge, Homelab Pilot, curl).
type Crew struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   CrewSpec   `json:"spec,omitempty"`
	Status CrewStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// CrewList contains a list of Crew
type CrewList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Crew `json:"items"`
}

func init() {
	registerTypes(&Crew{}, &CrewList{})
}
