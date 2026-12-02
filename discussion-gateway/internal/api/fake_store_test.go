package api

import (
	"context"
	"errors"
	"sort"
	"sync"
	"time"

	"github.com/kubemoot/kubemoot/operator/pkg/mootstore"
)

var errStoreDown = errors.New("the store is down")

// fakeStore is a Moot store held in memory: facts by scope, and how many facts each conversation
// produced, with a record of every call so a test can see which scope a request named.
type fakeStore struct {
	mu sync.Mutex
	// facts are the live facts by scope, keyed "<kind>/<ref>".
	facts map[string][]mootstore.Fact
	// produced counts, by conversation id, the facts only that conversation produced.
	produced map[string]int
	// calls records "export kind/ref", "erase kind/ref" and "erase-conversation id".
	calls []string
	down  bool
}

func newFakeStore() *fakeStore {
	return &fakeStore{facts: map[string][]mootstore.Fact{}, produced: map[string]int{}}
}

func scopeKey(kind, ref string) string { return kind + "/" + ref }

// put adds a fact with a topic and a key to a scope.
func (s *fakeStore) put(kind, ref, topic, key, text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := scopeKey(kind, ref)
	s.facts[k] = append(s.facts[k], mootstore.Fact{ID: topic + "/" + key, Text: text, Scope: kind,
		Attributes: map[string]string{"topic": topic, "key": key, "learnedBy": testAgent},
		CreatedAt:  time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)})
}

// breakIt makes every later call fail, as a store that cannot be reached.
func (s *fakeStore) breakIt() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.down = true
}

func (s *fakeStore) count(kind, ref string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.facts[scopeKey(kind, ref)])
}

func (s *fakeStore) called() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := append([]string(nil), s.calls...)
	sort.Strings(out)
	return out
}

func (s *fakeStore) Export(_ context.Context, kind, ref string) ([]mootstore.Fact, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, "export "+scopeKey(kind, ref))
	if s.down {
		return nil, errStoreDown
	}
	return append([]mootstore.Fact(nil), s.facts[scopeKey(kind, ref)]...), nil
}

func (s *fakeStore) EraseScope(_ context.Context, kind, ref string) (mootstore.Erased, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, "erase "+scopeKey(kind, ref))
	if s.down {
		return mootstore.Erased{}, errStoreDown
	}
	n := len(s.facts[scopeKey(kind, ref)])
	delete(s.facts, scopeKey(kind, ref))
	return mootstore.Erased{Facts: n}, nil
}

func (s *fakeStore) EraseConversation(ctx context.Context, id string) (mootstore.Erased, error) {
	if err := ctx.Err(); err != nil {
		return mootstore.Erased{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, "erase-conversation "+id)
	if s.down {
		return mootstore.Erased{}, errStoreDown
	}
	n := s.produced[id]
	delete(s.produced, id)
	return mootstore.Erased{Facts: n}, nil
}

// withStore installs the fake store on a handler, for the server helpers.
func withStore(s *fakeStore) func(*Handler) {
	return func(h *Handler) { h.WithMemoryStore(s) }
}

// producedBy is how many facts only the conversation or thread produced that the store still holds.
func (s *fakeStore) producedBy(id string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.produced[id]
}

func mootstoreFact(id, text string) mootstore.Fact { return mootstore.Fact{ID: id, Text: text} }
