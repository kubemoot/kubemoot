// Package store is the Moot store contract: operations over records, never
// keys. One suite (package contract) runs against every implementation, so a
// behaviour that is not in the contract is not a behaviour a caller may use.
// Nothing here names a key, a bucket, a table or a subject.
//
// The data rule (CheckWrite in policy.go) is written once above the backends:
// people data off by default, project facts kept with the conversation they
// came from, credentials never stored, audit content-free.
package store

import (
	"context"
	"errors"
	"time"
)

// HotWindow is the longest anything about a person lives when the installer
// has not opted in to people data (store.people: off).
const HotWindow = 24 * time.Hour

var (
	// ErrNotFound is returned for a missing record and for a record the caller
	// does not own, so existence is never revealed to a non-owner.
	ErrNotFound = errors.New("store: not found")
	// ErrBadVector is returned when a vector does not match the store's dimension.
	ErrBadVector = errors.New("store: vector dimension mismatch")
	// ErrInvalid is returned for input the contract refuses: a malformed id or
	// scope, an empty or oversized text.
	ErrInvalid = errors.New("store: invalid input")
	// ErrExists is returned by a write in WriteAdd mode when the scope already holds a live fact with the id.
	ErrExists = errors.New("store: already exists")
	// ErrUnavailable is returned when the backend cannot be reached. Callers
	// fail closed on it.
	ErrUnavailable = errors.New("store: unavailable")
	// ErrDimensionPinned is returned at open when the Moot's pinned embedding
	// dimension differs from the configured one. A model change is a
	// re-embedding migration, never a silent reconfiguration.
	ErrDimensionPinned = errors.New("store: the Moot's embedding dimension is pinned to another value")
)

// Capabilities declares what a backend can do beyond the common contract, so
// callers and tests read it instead of asking which backend they have.
type Capabilities struct {
	// SemanticRecall is true when Recall ranks by the supplied vector. False
	// means word overlap on the text only; a reindexer then has nothing to do.
	SemanticRecall bool
	// VectorDim is the embedding dimension pinned for this Moot.
	VectorDim int
	// People is store.people: whether this Moot keeps data about people. A
	// caller reads it to know whether to name a person as the source of a fact
	// (the store refuses an identified source when it is off).
	People bool
}

// SweepReport says what one Sweep did.
type SweepReport struct {
	// Expired counts records physically removed because they were past their retention.
	Expired int
	// Repaired counts index entries the sweep added or removed to make them
	// agree with the records (a crashed write leaves a gap; erasure must never miss a fact).
	Repaired int
}

// Store is the whole seam: four facets plus lifecycle.
type Store interface {
	Conversations
	Memory
	Records
	Erasure

	Capabilities() Capabilities
	// Sweep physically removes everything past its retention and repairs
	// indexes. Reads never return expired records whether or not Sweep has run.
	// The service runs it on a schedule (see Config in the service), because a
	// backend with soft retention needs it for correctness and one with hard
	// deletion needs it for physical removal.
	Sweep(ctx context.Context) (SweepReport, error)
	Close() error
}

// Turn is one message of a conversation. The store sets At. Crew names the
// crew that convened the discussion the turn belongs to; it may be empty.
type Turn struct {
	Role string
	Text string
	Crew string
	At   time.Time
}

// ConversationSummary is the list row. It names no owner: the store keeps only
// a keyed hash of the owner, and a caller only ever sees its own.
type ConversationSummary struct {
	ID        string
	Title     string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Conversation is one conversation with its turns, oldest first.
type Conversation struct {
	ConversationSummary
	Turns []Turn
}

// ListOptions bounds ListConversations. Zero Since means all; zero Limit means 50.
type ListOptions struct {
	Since time.Time
	Limit int
}

// ClaimResult is the outcome of the owner race.
type ClaimResult struct {
	// Won is true for the one claimant that created the record.
	Won bool
	// Owned is true when the caller is the owner after the race (always when Won).
	Owned bool
}

// Conversations is the facet the door authorizes against.
type Conversations interface {
	// Claim makes owner the owner of id if nobody owns it yet. Exactly one
	// concurrent claimant wins; every caller learns whether it owns the record.
	Claim(ctx context.Context, id, owner, title string) (ClaimResult, error)
	// AppendTurn adds a turn. A caller who is not the owner gets ErrNotFound.
	AppendTurn(ctx context.Context, id, owner string, t Turn) error
	// ListConversations returns the owner's conversations, most recently
	// updated first, updated at or after opts.Since, at most opts.Limit.
	ListConversations(ctx context.Context, owner string, opts ListOptions) ([]ConversationSummary, error)
	// GetConversation reads one conversation. A non-owner gets ErrNotFound.
	GetConversation(ctx context.Context, id, owner string) (Conversation, error)
}

// Scope is where a fact lives.
type Scope string

// The four memory scopes.
const (
	ScopeMoot   Scope = "moot"
	ScopeCrew   Scope = "crew"
	ScopePerson Scope = "person"
	// ScopeTrial is the memory of one fitness trial: cold when the trial starts, erased when it ends,
	// and never the crew's own scope.
	ScopeTrial Scope = "trial"
)

// ScopeRef names a scope. Ref is empty for the Moot, the crew name (a DNS
// label) for a crew, the principal for a person, and TrialRef (the crew that
// owns the trial and the CrewFitness name) for a trial.
type ScopeRef struct {
	Scope Scope
	Ref   string
}

// Source says where a fact came from. Principal is raw on the way in; the
// store keeps only a keyed hash. A fact with no source at all cannot be erased
// by person or by conversation, so callers always pass one.
type Source struct {
	ConversationID string
	Principal      string
}

// WriteMode says what a write may do when the id is, or is not, already a live fact of the scope.
type WriteMode string

// The write modes. The check and the write are one atomic step in each backend, so of a concurrent
// add and edit of one id exactly one of them can win.
const (
	// WriteAny creates the fact, or merges or replaces the one that is there (the default).
	WriteAny WriteMode = ""
	// WriteAdd creates the fact and fails with ErrExists when a live fact has the id.
	WriteAdd WriteMode = "add"
	// WriteEdit merges or replaces the fact and fails with ErrNotFound when no live fact has the id.
	WriteEdit WriteMode = "edit"
)

// Valid reports whether m is a mode the contract defines.
func (m WriteMode) Valid() bool { return m == WriteAny || m == WriteAdd || m == WriteEdit }

// Fact is a write. The vector is supplied by the caller (the store never picks
// a model); it may be nil when no embedding model was available, and a
// reindexer supplies it later (Unembedded and SetVector).
type Fact struct {
	ID         string
	Text       string
	Attributes map[string]string // small labels such as topic, key and the agent that learned it
	Vector     []float32
	Source     Source
	// Mode is the write's condition on the id; the zero value is WriteAny.
	Mode WriteMode
}

// SourceRecord is a stored provenance entry: the principal is pseudonymous.
type SourceRecord struct {
	ConversationID string
	PrincipalHash  string
}

// StoredFact is a fact as read back.
type StoredFact struct {
	ID         string
	Text       string
	Attributes map[string]string
	Scope      Scope
	Sources    []SourceRecord
	CreatedAt  time.Time
	UpdatedAt  time.Time
	UsedAt     time.Time
	// ExpiresAt is when the fact ages out unless it is used or written again; zero when it never does.
	ExpiresAt time.Time
}

// ReceiptStatus is the outcome of a memory write.
type ReceiptStatus string

// Receipt statuses, after the Open Memory Protocol receipts.
const (
	// Accepted: a new fact.
	Accepted ReceiptStatus = "accepted"
	// Merged: the id existed with the same text; provenance was added and the use time refreshed.
	Merged ReceiptStatus = "merged"
	// Replaced: the id existed with other text. Fresh discovery wins: the text,
	// attributes and vector are the new ones and the sources are the new write's
	// alone, because the earlier words are gone and so is their link.
	Replaced ReceiptStatus = "replaced"
	// Rejected: the data rule refused the write; Reason says why.
	Rejected ReceiptStatus = "rejected"
)

// Receipt answers a write.
type Receipt struct {
	Status ReceiptStatus
	Reason string
}

// RecallQuery asks for K facts of one scope. Zero K means 5; at most MaxRecall.
type RecallQuery struct {
	Text   string
	Vector []float32
	K      int
}

// Hit is one recalled fact.
type Hit struct {
	Fact StoredFact
	// Score orders Relevant hits within one result only; its scale differs per backend.
	Score float64
	// Relevant is true when the fact matched the question: it shares a word
	// with it, or its vector is at least Config.MinSimilarity close.
	Relevant bool
}

// Memory is the facet shaped like an Open Memory Protocol object.
type Memory interface {
	// Write applies the data rule, then creates, merges or replaces the fact. A fact the scope forgot
	// is rejected with ReasonForgotten.
	// A new fact over the scope's cap evicts the least recently used.
	Write(ctx context.Context, ref ScopeRef, f Fact) (Receipt, error)
	// Recall returns up to K facts of one scope, best first. The contract when
	// nothing is relevant: the result is the scope's most recently used facts,
	// all with Relevant false. When some are relevant they come first and the
	// rest fill the remaining places by recency, so a caller that wants only
	// relevant facts filters on Relevant. Recall refreshes the use time of the
	// facts it returns (at most once per Config.TouchAfter), which feeds the
	// least-recently-used eviction and the fact time to live. It never returns
	// a fact past its retention.
	Recall(ctx context.Context, ref ScopeRef, q RecallQuery) ([]Hit, error)
	// PromoteCrew moves every fact of a retiring crew to the Moot, keeping provenance.
	// Only the crew's scope moves: no person's scope is read, so nothing a person
	// asked to be remembered is promoted. The crew's scope is empty afterwards.
	PromoteCrew(ctx context.Context, crew string) (int, error)
	// Export returns every live fact of one scope, oldest first, with no sources
	// and no vectors: the pseudonymous links stay in the store. A scope names
	// exactly its own facts, so exporting a person's scope never includes
	// another person's, the Moot's or a crew's.
	Export(ctx context.Context, ref ScopeRef) ([]StoredFact, error)
	// DeleteFact removes one fact of one scope by id, with its provenance links, and reports whether
	// there was one; a fact it removes leaves a forgotten record, so its id stays erased. A fact in
	// another scope with the same id is untouched. Nothing is audited here: the caller records what it did.
	DeleteFact(ctx context.Context, ref ScopeRef, id string) (bool, error)
	// Forgotten returns the ids, of those asked about, that an erasure removed from the scope. Every
	// erasure of a fact (by conversation, by person, by scope, by id) leaves a content-free forgotten
	// record, and Write refuses a fact whose id the scope has one for, with the reason ReasonForgotten.
	// Eviction, expiry and promotion are not erasure and leave none. A record holds only a keyed hash of
	// the scope and the id and the time, is kept as long as the Moot, and is never exported.
	Forgotten(ctx context.Context, ref ScopeRef, ids []string) ([]string, error)
	// Unembedded lists up to limit facts stored without a vector, oldest first.
	// A reindexer embeds them through the model servers and calls SetVector.
	Unembedded(ctx context.Context, limit int) ([]Pending, error)
	// SetVector gives a fact its vector. ErrNotFound when the fact is gone.
	SetVector(ctx context.Context, handle string, v []float32) error
}

// Pending is a fact waiting for a vector. Handle is opaque: it names the fact
// for SetVector without exposing a person's scope.
type Pending struct {
	Handle string
	Text   string
}

// AuditEntry is content-free: ids only.
type AuditEntry struct {
	Principal string // raw; "" for the system
	Action    string
	Objects   []string
}

// AuditRecord is an entry as read back.
type AuditRecord struct {
	At            time.Time
	PrincipalHash string
	Action        string
	Objects       []string
}

// AuditQuery filters ListAudit. Empty Principal or Action means any.
type AuditQuery struct {
	Principal string
	Action    string
	Since     time.Time
	Limit     int
}

// FitnessScore is one per-run, per-scenario row. RunID plus Scenario is unique.
type FitnessScore struct {
	RunID    string
	Crew     string
	Suite    string
	Scenario string
	Score    float64
	At       time.Time
}

// FitnessQuery filters FitnessHistory. Empty Scenario means any.
type FitnessQuery struct {
	Crew     string
	Scenario string
	Since    time.Time
	Limit    int
}

// Records is the facet for audit and fitness history. Audit is append-only:
// the contract has no update or delete for it.
type Records interface {
	AppendAudit(ctx context.Context, e AuditEntry) error
	ListAudit(ctx context.Context, q AuditQuery) ([]AuditRecord, error)
	// AppendFitness is idempotent on (RunID, Scenario); inserted reports
	// whether the row was new.
	AppendFitness(ctx context.Context, s FitnessScore) (inserted bool, err error)
	// FitnessHistory returns rows newest first.
	FitnessHistory(ctx context.Context, q FitnessQuery) ([]FitnessScore, error)
}

// EraseReport says what an erasure removed.
type EraseReport struct {
	Conversations  int
	Facts          int // facts deleted because no source remained
	SourcesDropped int // provenance entries removed from facts that survive
}

// Erasure reaches everything derived from a person or a conversation,
// including facts promoted to the Moot or a crew, and forgets a whole scope
// on request. Each writes one audit entry.
// A fact two people produced survives one person's erasure with that person's
// link removed; a fact with no recorded source cannot be reached.
type Erasure interface {
	EraseConversation(ctx context.Context, id string) (EraseReport, error)
	ErasePrincipal(ctx context.Context, principal string) (EraseReport, error)
	// EraseScope deletes every fact of one scope, whatever its sources, even one
	// past its retention that no sweep has removed: it is erasure by prefix. It
	// forgets the Moot's, a crew's, one person's or one trial's scope and nothing outside it.
	// It does not follow sources into other scopes (ErasePrincipal does). The
	// audit entry names the scope and, for a person, their keyed hash.
	EraseScope(ctx context.Context, ref ScopeRef) (EraseReport, error)
}
