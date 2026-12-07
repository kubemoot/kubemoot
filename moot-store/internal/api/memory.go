package api

import (
	"context"

	"github.com/kubemoot/kubemoot/moot-store/internal/store"
	"github.com/kubemoot/kubemoot/moot-store/internal/workload"
)

// personRef is the person a scope names, "" when it is not a person scope.
func personRef(ref store.ScopeRef) string {
	if ref.Scope == store.ScopePerson {
		return ref.Ref
	}
	return ""
}

// writtenFor is the person a write names: the owner of a person scope, else the person a fact is
// linked to, so a runtime cannot link a fact to someone it holds no assertion for.
func writtenFor(r *writeRequest) string {
	if who := personRef(r.Scope.ref()); who != "" {
		return who
	}
	return r.Fact.Source.Principal
}

func (s scopeJSON) ref() store.ScopeRef {
	if s.Scope == string(store.ScopeTrial) {
		// A trial names its owner. With no crew the reference stays empty and the store refuses it.
		ref := ""
		if s.Crew != "" {
			ref = store.TrialRef(s.Crew, s.Ref)
		}
		return store.ScopeRef{Scope: store.ScopeTrial, Ref: ref}
	}
	return store.ScopeRef{Scope: store.Scope(s.Scope), Ref: s.Ref}
}

// bindTrial gives an agent runtime's trial scope its own crew when the request names none, so a
// runtime reaches the trials of its crew by the CrewFitness name alone.
func bindTrial(wl workload.Workload, s *scopeJSON) {
	if s.Scope == string(store.ScopeTrial) && s.Crew == "" && wl.Component == workload.AgentRuntime {
		s.Crew = wl.Crew
	}
}

// memory registers the memory operations. Crew confinement is here: a request
// that names a crew scope is allowed only for the crew its caller is registered
// for, and the person a request names is the caller's assertion, which is why
// only an agent's runtime (never a model's text) is allowed to name one.
func (h *Handler) memory() {
	s := h.store
	register(h, endpoint[writeRequest, writeResponse]{
		path: "/v1/memory/write",
		bind: func(wl workload.Workload, r *writeRequest) { bindTrial(wl, &r.Scope) },
		authorize: func(wl workload.Workload, r *writeRequest) bool {
			ref := r.Scope.ref()
			return allowed(wl, writeOp(ref), crewOf(ref))
		},
		person: writtenFor,
		call: func(ctx context.Context, r *writeRequest) (*writeResponse, error) {
			f := factIn(r.Fact)
			f.Mode = store.WriteMode(r.Mode)
			rc, err := s.Write(ctx, r.Scope.ref(), f)
			return &writeResponse{Status: string(rc.Status), Reason: rc.Reason}, err
		},
	})
	register(h, endpoint[recallRequest, recallResponse]{
		path: "/v1/memory/recall",
		bind: func(wl workload.Workload, r *recallRequest) { bindTrial(wl, &r.Scope) },
		authorize: func(wl workload.Workload, r *recallRequest) bool {
			ref := r.Scope.ref()
			return allowed(wl, recallOp(ref), crewOf(ref))
		},
		person: func(r *recallRequest) string { return personRef(r.Scope.ref()) },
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
	register(h, endpoint[deleteRequest, deleteResponse]{
		path: "/v1/memory/delete",
		authorize: func(wl workload.Workload, r *deleteRequest) bool {
			// Only the Moot's and a crew's facts: a person's are removed by erasure, through the door.
			return r.Scope.Scope != string(store.ScopePerson) && allowed(wl, opDelete, crewOf(r.Scope.ref()))
		},
		call: func(ctx context.Context, r *deleteRequest) (*deleteResponse, error) {
			ok, err := s.DeleteFact(ctx, r.Scope.ref(), r.ID)
			return &deleteResponse{Deleted: ok}, err
		},
	})
	register(h, endpoint[forgottenRequest, forgottenResponse]{
		path: "/v1/memory/forgotten",
		authorize: func(wl workload.Workload, r *forgottenRequest) bool {
			// The operator's dry run of an import asks which ids a scope forgot; never a person's scope.
			return r.Scope.Scope != string(store.ScopePerson) && allowed(wl, opDelete, crewOf(r.Scope.ref()))
		},
		call: func(ctx context.Context, r *forgottenRequest) (*forgottenResponse, error) {
			if len(r.IDs) > store.MaxForgottenIDs {
				return nil, store.ErrInvalid
			}
			ids, err := s.Forgotten(ctx, r.Scope.ref(), r.IDs)
			return &forgottenResponse{Forgotten: ids}, err
		},
	})
	register(h, endpoint[exportRequest, exportResponse]{
		path: "/v1/memory/export",
		authorize: func(wl workload.Workload, r *exportRequest) bool {
			return allowed(wl, exportOp(r.Scope.ref()), "")
		},
		call: func(ctx context.Context, r *exportRequest) (*exportResponse, error) {
			facts, err := s.Export(ctx, r.Scope.ref())
			out := &exportResponse{Facts: make([]storedFactJSON, len(facts))}
			for i, f := range facts {
				out.Facts[i] = storedFactOut(f)
			}
			return out, err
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
	return hitJSON{Fact: storedFactOut(h.Fact), Score: h.Score, Relevant: h.Relevant}
}

// storedFactOut leaves the sources in the store: a reader gets facts, and a conversation id or a
// person's hash would be a handle to correlate people across crews.
func storedFactOut(f store.StoredFact) storedFactJSON {
	out := storedFactJSON{
		ID: f.ID, Text: f.Text, Attributes: f.Attributes, Scope: string(f.Scope),
		CreatedAt: f.CreatedAt, UpdatedAt: f.UpdatedAt, UsedAt: f.UsedAt,
	}
	if !f.ExpiresAt.IsZero() {
		out.ExpiresAt = &f.ExpiresAt
	}
	return out
}
