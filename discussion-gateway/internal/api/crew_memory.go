package api

import (
	"context"
	"net/http"
	"strings"
	"time"

	operatorscope "github.com/kubemoot/kubemoot/operator/pkg/crewscope"
	"github.com/kubemoot/kubemoot/operator/pkg/mootstore"
)

// memoryReadTimeout bounds one read of the store's memory: one export for each scope shown.
const memoryReadTimeout = 20 * time.Second

// scopeMoot, scopeCrew and scopePerson say whose a fact is on the wire.
const (
	scopeMoot   = mootstore.ScopeMoot
	scopeCrew   = mootstore.ScopeCrew
	scopePerson = mootstore.ScopePerson
)

// crewMemoryFact is one fact as the dashboard shows it. A person's fact never carries the person's id.
type crewMemoryFact struct {
	Namespace string `json:"namespace"`
	// Crew is the crew the fact belongs to: empty for a fact of the Moot, which every crew shares, and
	// for a person's fact, which belongs to the person in every crew.
	Crew      string `json:"crew"`
	Topic     string `json:"topic"`
	Key       string `json:"key"`
	Value     string `json:"value"`
	LearnedBy string `json:"learnedBy"`
	LearnedAt string `json:"learnedAt"`
	UsedAt    string `json:"usedAt"`
	// Scope is "moot" for a fact the Moot keeps, "crew" for one of the crew and "person" for one about the caller.
	Scope string `json:"scope"`
}

// crewMemoryList is the answer of GET /api/v1/discussions/{crew}/memory.
type crewMemoryList struct {
	Facts []crewMemoryFact `json:"facts"`
	// Skipped counts entries that could not be read as a fact; they are reported, never hidden.
	Skipped int `json:"skipped,omitempty"`
}

// getCrewMemory answers GET /api/v1/discussions/{crew}/memory with the memory the crew works from,
// read from the Moot store with the gateway's own credential: the dashboard holds none. Three
// explicit scopes are shown: the Moot's (shared by every crew), the crew's, and, for a verified
// person, their own. A person's scope is never another person's: the id is the verified caller's,
// never anything in the request. A caller who is not a person sees the Moot's and the crew's. An
// install with no store has no memory, which is an empty list.
func (h *Handler) getCrewMemory(w http.ResponseWriter, r *http.Request) {
	scope, ok := h.scopeFor(w, r.PathValue("crew"))
	if !ok {
		return
	}
	if h.memory == nil {
		writeJSON(w, http.StatusOK, crewMemoryList{Facts: []crewMemoryFact{}})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), memoryReadTimeout)
	defer cancel()
	out := crewMemoryList{Facts: []crewMemoryFact{}}
	reads := []struct{ kind, ref string }{{scopeMoot, ""}, {scopeCrew, scope.Crew}}
	if person := h.memoryPerson(r); person != "" {
		reads = append(reads, struct{ kind, ref string }{scopePerson, person})
	}
	for _, read := range reads {
		facts, err := h.memory.Export(ctx, read.kind, read.ref)
		if err != nil {
			handlerLog.Error(err, "Could not read the memory of a scope", "crew", scope.Crew, "scope", read.kind)
			httpError(w, http.StatusServiceUnavailable, "could not read the memory")
			return
		}
		for _, f := range facts {
			out.Facts = append(out.Facts, memoryFactOf(scope.Namespace, read.kind, read.ref, f))
		}
	}
	writeJSON(w, http.StatusOK, out)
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

// memoryFactOf maps a stored fact to the dashboard's. The topic and key are the attributes the agent
// wrote; a fact without them (one the Moot promoted keeps them) shows its id as the key.
func memoryFactOf(namespace, kind, ref string, f mootstore.Fact) crewMemoryFact {
	fact := crewMemoryFact{Namespace: namespace, Topic: f.Attributes["topic"], Key: f.Attributes["key"],
		Value: f.Text, LearnedBy: f.Attributes["learnedBy"], Scope: kind}
	if kind == scopeCrew {
		fact.Crew = ref
	}
	if fact.Key == "" {
		topic, key, found := strings.Cut(f.ID, "/")
		if found && fact.Topic == "" {
			fact.Topic = topic
		}
		fact.Key = key
		if !found {
			fact.Key = f.ID
		}
	}
	if !f.CreatedAt.IsZero() {
		fact.LearnedAt = f.CreatedAt.Format(time.RFC3339Nano)
	}
	if !f.UsedAt.IsZero() {
		fact.UsedAt = f.UsedAt.Format(time.RFC3339Nano)
	}
	return fact
}
