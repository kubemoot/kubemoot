package api

import (
	"context"

	"github.com/kubemoot/kubemoot/operator/pkg/bus"
)

const (
	scopeCrewRecruit  = "crew"
	recruitPhaseReady = "Ready"
)

// isOwnSubcrew says whether the callee is the independent sub-crew the caller's own thread asked for and the operator
// formed, which is Ready. The parent reaches it by this call and by no other path; the Moot's pair list never names it,
// because its name is made at the time and no installer could have listed it. A request that cannot be read is no.
func (h *Handler) isOwnSubcrew(ctx context.Context, callerCrew string, req bus.PeerAskRequest) bool {
	if h.recruitments == nil || req.Callee == "" || req.ThreadID == "" {
		return false
	}
	recs, err := h.recruitments.List(ctx)
	if err != nil {
		return false
	}
	for _, rec := range recs {
		if formedSubcrewFor(rec, callerCrew, req) {
			return true
		}
	}
	return false
}

// formedSubcrewFor says whether one record is a Ready independent sub-crew formed for this caller's thread and named
// as the callee.
func formedSubcrewFor(rec Recruitment, callerCrew string, req bus.PeerAskRequest) bool {
	return rec.Scope == scopeCrewRecruit && rec.Phase == recruitPhaseReady && rec.Crew == callerCrew &&
		rec.ThreadID == req.ThreadID && rec.SubCrew == req.Callee
}
