// Package store is the Moot store contract: operations over records, never keys.
//
// Spike S2. One suite (package contract) runs against every implementation.
// Nothing here names a key, a bucket, a table or a subject.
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
	// ErrUnavailable is returned when the backend cannot be reached. Callers
	// fail closed on it.
	ErrUnavailable = errors.New("store: unavailable")
)

// Config holds the data rule's switches. The clock is injectable so retention
// is tested by moving time, never by sleeping.
type Config struct {
	// People is store.people. Off keeps conversation text and owner records for
	// at most HotWindow, refuses person memory, and refuses to record a person
	// as the source of a Moot or crew fact (so nothing can outlive the window
	// that erasure by person could not reach).
	People bool
	// ConversationRetention applies when People is on. Zero means keep.
	ConversationRetention time.Duration
	// PersonFactRetention applies to person-scope facts. Zero means keep.
	PersonFactRetention time.Duration
	// HashKey keys the pseudonym of a principal (provenance, audit, person scope).
	HashKey []byte
	// VectorDim is the embedding dimension the store accepts.
	VectorDim int
	// Now is the clock. Nil means time.Now.
	Now func() time.Time
}

// Capabilities declares what a backend can do beyond the common contract, so
// callers and tests read it instead of asking which backend they have.
type Capabilities struct {
	// SemanticRecall is true when Recall ranks by the supplied vector. False
	// means word overlap on the text.
	SemanticRecall bool
}

// Store is the whole seam: four facets plus lifecycle.
type Store interface {
	Conversations
	Memory
	Records
	Erasure

	Capabilities() Capabilities
	// Sweep physically removes everything past its retention. Reads never
	// return expired records whether or not Sweep has run.
	Sweep(ctx context.Context) (removed int, err error)
	Close() error
}

// Turn is one message of a conversation. The store sets At.
type Turn struct {
	Role string
	Text string
	At   time.Time
}

// ConversationSummary is the list row.
type ConversationSummary struct {
	ID        string
	Owner     string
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
	Owner string // the owner after the race, whoever won
	Won   bool
}

// Conversations is the facet the door authorizes against.
type Conversations interface {
	// Claim makes owner the owner of id if nobody owns it yet. Exactly one
	// concurrent claimant wins; every caller learns the winner.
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

// The three memory scopes.
const (
	ScopeMoot   Scope = "moot"
	ScopeCrew   Scope = "crew"
	ScopePerson Scope = "person"
)

// ScopeRef names a scope. Ref is empty for the Moot, the crew name for a
// crew, the principal for a person.
type ScopeRef struct {
	Scope Scope
	Ref   string
}

// Source says where a fact came from. Principal is raw on the way in; the
// store keeps only a keyed hash.
type Source struct {
	ConversationID string
	Principal      string
}

// Fact is a write. The vector is supplied by the caller (the store never picks
// a model); it may be nil when no embedding model was available.
type Fact struct {
	ID     string
	Text   string
	Vector []float32
	Source Source
}

// SourceRecord is a stored provenance entry: the principal is pseudonymous.
type SourceRecord struct {
	ConversationID string
	PrincipalHash  string
}

// StoredFact is a fact as read back.
type StoredFact struct {
	ID        string
	Text      string
	Scope     Scope
	Sources   []SourceRecord
	CreatedAt time.Time
	UpdatedAt time.Time
}

// ReceiptStatus is the outcome of a memory write.
type ReceiptStatus string

// Receipt statuses, after the Open Memory Protocol receipts.
const (
	Accepted ReceiptStatus = "accepted"
	Merged   ReceiptStatus = "merged"   // same id existed; provenance added
	Rejected ReceiptStatus = "rejected" // the data rule refused it
)

// Receipt answers a write.
type Receipt struct {
	Status ReceiptStatus
	Reason string
}

// RecallQuery asks for the top K facts of one scope.
type RecallQuery struct {
	Text   string
	Vector []float32
	K      int
}

// Hit is one recalled fact. Score orders hits within one result only; its
// scale differs per backend.
type Hit struct {
	Fact  StoredFact
	Score float64
}

// Memory is the facet shaped like an Open Memory Protocol object.
type Memory interface {
	Write(ctx context.Context, ref ScopeRef, f Fact) (Receipt, error)
	Recall(ctx context.Context, ref ScopeRef, q RecallQuery) ([]Hit, error)
	// PromoteCrew moves every fact of a retiring crew to the Moot, keeping
	// provenance, and returns how many moved.
	PromoteCrew(ctx context.Context, crew string) (int, error)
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
// including facts promoted to the Moot or a crew. Each writes one audit entry.
type Erasure interface {
	EraseConversation(ctx context.Context, id string) (EraseReport, error)
	ErasePrincipal(ctx context.Context, principal string) (EraseReport, error)
}

// Clock returns the configured clock.
func (c Config) Clock() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// EffectiveConversationRetention applies the people switch.
func (c Config) EffectiveConversationRetention() time.Duration {
	r := c.ConversationRetention
	if !c.People && (r == 0 || r > HotWindow) {
		return HotWindow
	}
	return r
}
