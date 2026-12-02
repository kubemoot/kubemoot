package api

import (
	"context"

	"github.com/kubemoot/kubemoot/moot-store/internal/store"
	"github.com/kubemoot/kubemoot/moot-store/internal/workload"
)

func (s scopeJSON) ref() store.ScopeRef {
	return store.ScopeRef{Scope: store.Scope(s.Scope), Ref: s.Ref}
}

// memory registers the memory operations. Crew confinement is here: a request
// that names a crew scope is allowed only for the crew its caller is registered
// for, and the person a request names is the caller's assertion, which is why
// only an agent's runtime (never a model's text) is allowed to name one.
func (h *Handler) memory() {
	s := h.store
	register(h, endpoint[writeRequest, writeResponse]{
		path: "/v1/memory/write",
		authorize: func(wl workload.Workload, r *writeRequest) bool {
			ref := r.Scope.ref()
			return allowed(wl, writeOp(ref), crewOf(ref))
		},
		call: func(ctx context.Context, r *writeRequest) (*writeResponse, error) {
			rc, err := s.Write(ctx, r.Scope.ref(), factIn(r.Fact))
			return &writeResponse{Status: string(rc.Status), Reason: rc.Reason}, err
		},
	})
	register(h, endpoint[recallRequest, recallResponse]{
		path: "/v1/memory/recall",
		authorize: func(wl workload.Workload, r *recallRequest) bool {
			ref := r.Scope.ref()
			return allowed(wl, recallOp(ref), crewOf(ref))
		},
		call: func(ctx context.Context, r *recallRequest) (*recallResponse, error) {
			hits, err := s.Recall(ctx, r.Scope.ref(), store.RecallQuery{Text: r.Query.Text, Vector: r.Query.Vector,
				K: r.Query.K})
			out := &recallResponse{Hits: make([]hitJSON, len(hits))}
			for i, h := range hits {
				out.Hits[i] = hitOut(h)
			}
			return out, err
		},
	})
	register(h, endpoint[promoteRequest, promoteResponse]{
		path:      "/v1/memory/promote",
		authorize: func(wl workload.Workload, r *promoteRequest) bool { return allowed(wl, opPromote, r.Crew) },
		call: func(ctx context.Context, r *promoteRequest) (*promoteResponse, error) {
			n, err := s.PromoteCrew(ctx, r.Crew)
			return &promoteResponse{Promoted: n}, err
		},
	})
	h.reindex()
}

// reindex registers the pair a reindexer uses to give facts their vectors.
func (h *Handler) reindex() {
	s := h.store
	register(h, endpoint[unembeddedRequest, unembeddedResponse]{
		path: "/v1/memory/unembedded", authorize: anyOf[unembeddedRequest](opReindex),
		call: func(ctx context.Context, r *unembeddedRequest) (*unembeddedResponse, error) {
			pending, err := s.Unembedded(ctx, r.Limit)
			out := &unembeddedResponse{Pending: make([]pendingJSON, len(pending))}
			for i, p := range pending {
				out.Pending[i] = pendingJSON{Handle: p.Handle, Text: p.Text}
			}
			return out, err
		},
	})
	register(h, endpoint[vectorRequest, emptyResponse]{
		path: "/v1/memory/vector", authorize: anyOf[vectorRequest](opReindex),
		call: func(ctx context.Context, r *vectorRequest) (*emptyResponse, error) {
			return &emptyResponse{}, s.SetVector(ctx, r.Handle, r.Vector)
		},
	})
}

func factIn(f factJSON) store.Fact {
	return store.Fact{
		ID: f.ID, Text: f.Text, Attributes: f.Attributes, Vector: f.Vector,
		Source: store.Source{ConversationID: f.Source.ConversationID, Principal: f.Source.Principal},
	}
}

func hitOut(h store.Hit) hitJSON {
	f := h.Fact
	out := storedFactJSON{
		ID: f.ID, Text: f.Text, Attributes: f.Attributes, Scope: string(f.Scope),
		CreatedAt: f.CreatedAt, UpdatedAt: f.UpdatedAt, UsedAt: f.UsedAt, Sources: []sourceRecordJSON{},
	}
	for _, s := range f.Sources {
		out.Sources = append(out.Sources, sourceRecordJSON{ConversationID: s.ConversationID,
			PrincipalHash: s.PrincipalHash})
	}
	return hitJSON{Fact: out, Score: h.Score, Relevant: h.Relevant}
}
