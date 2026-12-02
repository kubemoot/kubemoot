package store

import (
	"errors"
	"time"
)

// Defaults a zero Config field takes.
const (
	DefaultMaxFacts       = 5000
	DefaultMaxPersonFacts = 200
	DefaultTouchAfter     = 6 * time.Hour
	DefaultMinSimilarity  = 0.5
	DefaultListLimit      = 50
	DefaultRecallK        = 5
	// MaxRecall and MaxList bound one answer.
	MaxRecall = 100
	MaxList   = 500
)

// Config holds the data rule's switches and the memory policy. The clock is
// injectable so retention is tested by moving time, never by sleeping.
type Config struct {
	// People is store.people. Off keeps conversation text and owner records for
	// at most HotWindow, refuses person memory, and refuses to record a person
	// as the source of a Moot or crew fact (so nothing can outlive the window
	// that erasure by person could not reach).
	People bool
	// ConversationRetention applies when People is on. Zero means keep.
	ConversationRetention time.Duration
	// PersonFactRetention applies to person-scope facts, from their last write.
	// Zero means keep.
	PersonFactRetention time.Duration
	// FactTTL applies to Moot and crew facts, from their last use. Zero means keep.
	FactTTL time.Duration
	// MaxFacts caps one Moot or crew scope; MaxPersonFacts caps one person.
	// The least recently used go first.
	MaxFacts       int
	MaxPersonFacts int
	// TouchAfter is how stale a fact's use time must be before a recall
	// refreshes it, so recall does not rewrite on every question.
	TouchAfter time.Duration
	// MinSimilarity is the cosine similarity at which a vector match counts as
	// relevant. It depends on the embedding model; tune it per Moot.
	MinSimilarity float64
	// HashKey keys the pseudonym of a principal (owner, provenance, audit,
	// person scope). The per-Moot key is the forget-everyone lever: losing or
	// rotating it ends every link, and with it erasure by person.
	HashKey []byte
	// VectorDim is the embedding dimension the Moot pins at creation.
	VectorDim int
	// Now is the clock. Nil means time.Now.
	Now func() time.Time
}

// ErrConfig is returned for a Config no store can run with.
var ErrConfig = errors.New("store: invalid configuration")

// Validate checks what no default can supply: the hash key and the dimension.
func (c Config) Validate() error {
	if len(c.HashKey) < 16 {
		return errors.Join(ErrConfig, errors.New("the hash key must be at least 16 bytes"))
	}
	if c.VectorDim <= 0 || c.VectorDim > 16000 {
		return errors.Join(ErrConfig, errors.New("the vector dimension must be between 1 and 16000"))
	}
	return nil
}

// WithDefaults fills the zero fields that have a default.
func (c Config) WithDefaults() Config {
	if c.MaxFacts <= 0 {
		c.MaxFacts = DefaultMaxFacts
	}
	if c.MaxPersonFacts <= 0 {
		c.MaxPersonFacts = DefaultMaxPersonFacts
	}
	if c.TouchAfter <= 0 {
		c.TouchAfter = DefaultTouchAfter
	}
	if c.MinSimilarity <= 0 {
		c.MinSimilarity = DefaultMinSimilarity
	}
	return c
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

// ConversationExpiry is when a conversation touched now expires; zero means never.
func (c Config) ConversationExpiry() time.Time {
	r := c.EffectiveConversationRetention()
	if r == 0 {
		return time.Time{}
	}
	return c.Clock().Add(r)
}

// FactExpiry is when a fact of the scope, written or used now, expires; zero means never.
func (c Config) FactExpiry(scope Scope) time.Time {
	ttl := c.FactTTL
	if scope == ScopePerson {
		ttl = c.PersonFactRetention
	}
	if ttl <= 0 {
		return time.Time{}
	}
	return c.Clock().Add(ttl)
}

// ScopeCap is the most facts one scope holds.
func (c Config) ScopeCap(scope Scope) int {
	if scope == ScopePerson {
		return c.MaxPersonFacts
	}
	return c.MaxFacts
}

// Hash is the keyed pseudonym of a principal under this Config.
func (c Config) Hash(principal string) string { return HashPrincipal(c.HashKey, principal) }

// RecallK clamps a requested K.
func RecallK(k int) int {
	switch {
	case k <= 0:
		return DefaultRecallK
	case k > MaxRecall:
		return MaxRecall
	}
	return k
}

// ListLimit clamps a requested limit.
func ListLimit(n int) int {
	switch {
	case n <= 0:
		return DefaultListLimit
	case n > MaxList:
		return MaxList
	}
	return n
}
