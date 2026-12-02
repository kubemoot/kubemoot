package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/nats-io/nats.go/jetstream"

	"github.com/kubemoot/kubemoot/operator/pkg/crewmemory"
	operatorscope "github.com/kubemoot/kubemoot/operator/pkg/crewscope"

	"github.com/kubemoot/kubemoot/discussion-gateway/internal/crewscope"
)

// memoryReadTimeout bounds one read of a crew's memory: a listing and a get for each fact.
const memoryReadTimeout = 20 * time.Second

// scopeCrew and scopePerson say whose a fact is on the wire.
const (
	scopeCrew   = "crew"
	scopePerson = "person"
)

// crewMemoryFact is one fact as the dashboard shows it. A person's fact never carries the person's id.
type crewMemoryFact struct {
	Namespace string `json:"namespace"`
	Crew      string `json:"crew"`
	Topic     string `json:"topic"`
	Key       string `json:"key"`
	Value     string `json:"value"`
	LearnedBy string `json:"learnedBy"`
	LearnedAt string `json:"learnedAt"`
	UsedAt    string `json:"usedAt"`
	// Scope is "crew" for a fact of the crew and "person" for one about the caller.
	Scope string `json:"scope"`
}

// crewMemoryList is the answer of GET /api/v1/discussions/{crew}/memory.
type crewMemoryList struct {
	Facts []crewMemoryFact `json:"facts"`
	// Skipped counts entries that could not be read as a fact; they are reported, never hidden.
	Skipped int `json:"skipped,omitempty"`
}

// getCrewMemory answers GET /api/v1/discussions/{crew}/memory with the crew's working memory, read
// with the gateway's own credential: the dashboard holds none. The facts are scoped to the caller as
// the erasure of a person's facts is: a gateway that verifies no one keeps no facts about people and
// shows the crew's facts only; a verified person sees the crew's facts and their own, never another
// person's; a caller who is not a person (anonymous, or an id that cannot be a key segment) sees the
// crew's facts.
func (h *Handler) getCrewMemory(w http.ResponseWriter, r *http.Request) {
	scope, ok := h.scopeFor(w, r.PathValue("crew"))
	if !ok {
		return
	}
	js, ok := h.jetStreamFor(w)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), memoryReadTimeout)
	defer cancel()
	res, err := readCrewMemory(ctx, js, scope, h.memoryPerson(r))
	if err != nil {
		handlerLog.Error(err, "Could not read the crew's memory", "crew", scope.Crew)
		httpError(w, http.StatusServiceUnavailable, "could not read the crew's memory")
		return
	}
	writeJSON(w, http.StatusOK, crewMemoryAnswer(res))
}

// memoryPerson is the person whose facts the request may also read: the verified caller's own id,
// and empty when the caller is not a person this crew has verified.
func (h *Handler) memoryPerson(r *http.Request) string {
	if !h.enforcing() {
		return ""
	}
	caller := callerOf(r)
	if caller.Anonymous() || !operatorscope.ValidPersonID(caller.Principal.ID) {
		return ""
	}
	return caller.Principal.ID
}

// readCrewMemory reads the crew's facts, and the facts of person when it is not empty. A crew whose
// bucket does not exist holds no facts.
func readCrewMemory(
	ctx context.Context, js jetstream.JetStream, scope crewscope.Scope, person string,
) (crewmemory.ReadResult, error) {
	reader, err := newMemoryReader(ctx, js, scope.MemoryBucket())
	if errors.Is(err, jetstream.ErrBucketNotFound) || errors.Is(err, jetstream.ErrStreamNotFound) {
		return crewmemory.ReadResult{}, nil
	}
	if err != nil {
		return crewmemory.ReadResult{}, err
	}
	sc := operatorscope.Scope{Namespace: scope.Namespace, Crew: scope.Crew}
	if person == "" {
		return crewmemory.ReadFacts(reader, sc)
	}
	return crewmemory.ReadFactsOf(reader, sc, person)
}

func crewMemoryAnswer(res crewmemory.ReadResult) crewMemoryList {
	out := crewMemoryList{Facts: make([]crewMemoryFact, 0, len(res.Facts)), Skipped: len(res.Skipped)}
	for _, f := range res.Facts {
		fact := crewMemoryFact{Namespace: f.Scope.Namespace, Crew: f.Scope.Crew, Topic: f.Topic, Key: f.Key,
			Value: f.Value, LearnedBy: f.LearnedBy, Scope: scopeCrew}
		if f.Principal != "" {
			fact.Scope = scopePerson
		}
		if !f.LearnedAt.IsZero() {
			fact.LearnedAt = f.LearnedAt.Format(time.RFC3339Nano)
		}
		if !f.UsedAt.IsZero() {
			fact.UsedAt = f.UsedAt.Format(time.RFC3339Nano)
		}
		out.Facts = append(out.Facts, fact)
	}
	return out
}

// memoryReader reads one crew's memory bucket with the calls a read-only grant covers: the stream's
// info for the keys (as the agents list them, with no consumer made) and a get for each value.
type memoryReader struct {
	ctx    context.Context
	stream jetstream.Stream
	kv     jetstream.KeyValue
	prefix string
}

func newMemoryReader(ctx context.Context, js jetstream.JetStream, bucket string) (*memoryReader, error) {
	kv, err := js.KeyValue(ctx, bucket)
	if err != nil {
		return nil, err
	}
	stream, err := js.Stream(ctx, "KV_"+bucket)
	if err != nil {
		return nil, err
	}
	return &memoryReader{ctx: ctx, stream: stream, kv: kv, prefix: "$KV." + bucket + "."}, nil
}

// ListKVKeys implements crewmemory.EntryReader.
func (m *memoryReader) ListKVKeys(string) ([]string, error) {
	info, err := m.stream.Info(m.ctx, jetstream.WithSubjectFilter(m.prefix+">"))
	if err != nil {
		return nil, err
	}
	keys := make([]string, 0, len(info.State.Subjects))
	for subject := range info.State.Subjects {
		keys = append(keys, subject[len(m.prefix):])
	}
	return keys, nil
}

// GetKVEntry implements crewmemory.EntryReader. A key that was deleted since the listing is an
// entry with no value, which the reader reports as skipped.
func (m *memoryReader) GetKVEntry(_, key string) (crewmemory.Entry, error) {
	entry, err := m.kv.Get(m.ctx, key)
	if errors.Is(err, jetstream.ErrKeyNotFound) {
		return crewmemory.Entry{}, nil
	}
	if err != nil {
		return crewmemory.Entry{}, err
	}
	return crewmemory.Entry{Value: entry.Value(), Revision: entry.Revision(), Created: entry.Created()}, nil
}
