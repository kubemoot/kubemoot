package api

import (
	"context"

	"github.com/kubemoot/kubemoot/moot-store/internal/store"
	"github.com/kubemoot/kubemoot/moot-store/internal/workload"
)

// records registers audit and fitness history.
func (h *Handler) records() {
	s := h.store
	register(h, endpoint[auditAppendRequest, emptyResponse]{
		path: "/v1/audit/append", authorize: anyOf[auditAppendRequest](opAuditAppend),
		call: func(ctx context.Context, r *auditAppendRequest) (*emptyResponse, error) {
			return &emptyResponse{}, s.AppendAudit(ctx, store.AuditEntry{Principal: r.Principal, Action: r.Action,
				Objects: r.Objects})
		},
	})
	register(h, endpoint[auditListRequest, auditListResponse]{
		path: "/v1/audit/list", authorize: anyOf[auditListRequest](opAuditList),
		call: func(ctx context.Context, r *auditListRequest) (*auditListResponse, error) {
			rows, err := s.ListAudit(ctx, store.AuditQuery{Principal: r.Principal, Action: r.Action, Since: r.Since,
				Limit: r.Limit})
			out := &auditListResponse{Entries: make([]auditRecordJSON, len(rows))}
			for i, e := range rows {
				out.Entries[i] = auditRecordJSON{At: e.At, PrincipalHash: e.PrincipalHash, Action: e.Action, Objects: e.Objects}
			}
			return out, err
		},
	})
	register(h, endpoint[fitnessJSON, fitnessAppendResponse]{
		path:      "/v1/fitness/append",
		authorize: func(wl workload.Workload, r *fitnessJSON) bool { return allowed(wl, opFitness, r.Crew) },
		call: func(ctx context.Context, r *fitnessJSON) (*fitnessAppendResponse, error) {
			ins, err := s.AppendFitness(ctx, store.FitnessScore{RunID: r.RunID, Crew: r.Crew, Suite: r.Suite,
				Scenario: r.Scenario, Score: r.Score, At: r.At})
			return &fitnessAppendResponse{Inserted: ins}, err
		},
	})
	register(h, endpoint[fitnessHistoryRequest, fitnessHistoryResponse]{
		path:      "/v1/fitness/history",
		authorize: func(wl workload.Workload, r *fitnessHistoryRequest) bool { return allowed(wl, opFitness, r.Crew) },
		call: func(ctx context.Context, r *fitnessHistoryRequest) (*fitnessHistoryResponse, error) {
			rows, err := s.FitnessHistory(ctx, store.FitnessQuery{Crew: r.Crew, Scenario: r.Scenario, Since: r.Since,
				Limit: r.Limit})
			out := &fitnessHistoryResponse{Scores: make([]fitnessJSON, len(rows))}
			for i, f := range rows {
				out.Scores[i] = fitnessJSON{RunID: f.RunID, Crew: f.Crew, Suite: f.Suite, Scenario: f.Scenario, Score: f.Score,
					At: f.At}
			}
			return out, err
		},
	})
}

// erasure registers erasure by conversation and by principal.
func (h *Handler) erasure() {
	s := h.store
	register(h, endpoint[eraseConversationRequest, eraseResponse]{
		path: "/v1/erase/conversation", authorize: anyOf[eraseConversationRequest](opErase),
		call: func(ctx context.Context, r *eraseConversationRequest) (*eraseResponse, error) {
			rep, err := s.EraseConversation(ctx, r.ID)
			return eraseOut(rep), err
		},
	})
	register(h, endpoint[erasePrincipalRequest, eraseResponse]{
		path: "/v1/erase/principal", authorize: anyOf[erasePrincipalRequest](opErase),
		call: func(ctx context.Context, r *erasePrincipalRequest) (*eraseResponse, error) {
			rep, err := s.ErasePrincipal(ctx, r.Principal)
			return eraseOut(rep), err
		},
	})
	register(h, endpoint[eraseScopeRequest, eraseResponse]{
		path: "/v1/erase/scope",
		authorize: func(wl workload.Workload, r *eraseScopeRequest) bool {
			return allowed(wl, eraseScopeOp(r.Scope.ref()), "")
		},
		call: func(ctx context.Context, r *eraseScopeRequest) (*eraseResponse, error) {
			rep, err := s.EraseScope(ctx, r.Scope.ref())
			return eraseOut(rep), err
		},
	})
}

func eraseOut(r store.EraseReport) *eraseResponse {
	return &eraseResponse{Conversations: r.Conversations, Facts: r.Facts, SourcesDropped: r.SourcesDropped}
}
