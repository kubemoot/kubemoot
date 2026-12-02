package api

import (
	"context"
	"net/http"

	"github.com/kubemoot/kubemoot/operator/pkg/mootstore"
)

// MemoryStore is the part of the Moot store's API the door uses: it reads a scope's facts and erases
// by scope or conversation. *mootstore.Client implements it.
type MemoryStore interface {
	Export(ctx context.Context, kind, ref string) ([]mootstore.Fact, error)
	EraseScope(ctx context.Context, kind, ref string) (mootstore.Erased, error)
	EraseConversation(ctx context.Context, id string) (mootstore.Erased, error)
}

// WithMemoryStore gives the door the Moot's store. Without it a memory view is empty and a memory
// erasure answers 503.
func (h *Handler) WithMemoryStore(s MemoryStore) *Handler {
	h.memory = s
	return h
}

const errNoMemoryStore = "this install runs no Moot store, so no memory is kept or can be erased"

// storeOrRefuse is the store, or nil after answering 503 for an install without one.
func (h *Handler) storeOrRefuse(w http.ResponseWriter) MemoryStore {
	if h.memory == nil {
		httpError(w, http.StatusServiceUnavailable, errNoMemoryStore)
		return nil
	}
	return h.memory
}
