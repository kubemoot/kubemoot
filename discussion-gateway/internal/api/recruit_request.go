package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/kubemoot/kubemoot/operator/pkg/bus"
	"github.com/kubemoot/kubemoot/operator/pkg/identity"
	"github.com/kubemoot/kubemoot/operator/pkg/mesh"
)

// A crew's agent asks for help through the request_help tool, and the door makes the request on its behalf: it
// verifies the token as a peer call does, takes the person from the conversation's owner record, and publishes the
// request to the crew's recruit stream, which only the door may do. The operator's intake makes the Recruitment;
// the door never creates one. The call returns when the Recruitment reaches a final state, which the door reads from
// the record, and a deadline ends the wait only as a safety net.

const (
	maxRecruitBody  = 16 << 10
	maxPurposeChars = 512
	// recruitSafetyNet ends a wait whose Recruitment never reaches a final state. The normal end is the state.
	recruitSafetyNet = 15 * time.Minute
	requestIDBytes   = 4

	outcomePending    = "Pending"
	outcomeEnded      = "Ended"
	recruitScopeAgent = "agent"
	recruitScopeCrew  = "crew"
	memoryMoot        = "moot"
	memoryCrew        = "crew-only"
)

// finalRecruitPhases are the phases a request_help call returns on.
var finalRecruitPhases = map[string]bool{
	"Ready": true, "Refused": true, "Failed": true, "Retired": true, "Promoted": true,
}

// invalidRecruitAsk is why a body cannot be a request for help, or "".
func invalidRecruitAsk(req bus.RecruitAskRequest) string {
	if why := invalidRecruitFields(req); why != "" {
		return why
	}
	return invalidRecruitScope(req)
}

// invalidRecruitFields is why the ids, the purpose or the memory of a body are wrong, or "".
func invalidRecruitFields(req bus.RecruitAskRequest) string {
	switch {
	case !threadToken(req.ThreadID):
		return "threadId is not a thread id"
	case !validConversationID(req.ConversationID):
		return "conversationId is required: the conversation the calling thread belongs to"
	case strings.TrimSpace(req.Purpose) == "" || len(req.Purpose) > maxPurposeChars:
		return "purpose is one sentence of 1 to 512 characters"
	case req.Memory != "" && req.Memory != memoryMoot && req.Memory != memoryCrew:
		return "memory is moot or crew-only"
	}
	return ""
}

// invalidRecruitScope is why the scope of a body and what it names are wrong, or "".
func invalidRecruitScope(req bus.RecruitAskRequest) string {
	switch req.Scope {
	case recruitScopeAgent:
		if len(req.Templates) == 0 || req.Definition != "" {
			return "scope agent names its templates and no definition"
		}
	case recruitScopeCrew:
		if req.Definition == "" || len(req.Templates) > 0 {
			return "scope crew names a definition and no templates"
		}
	default:
		return "scope is agent or crew"
	}
	return ""
}

// newRequestID is an id that fits the Recruitment's requestId pattern.
func newRequestID() (string, error) {
	b := make([]byte, requestIDBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "req-" + hex.EncodeToString(b), nil
}

// requestHelp answers POST /api/v1/recruitments/request. The crew is the one the verified ServiceAccount belongs
// to and the person is the conversation's owner, never anything the body names.
func (h *Handler) requestHelp(w http.ResponseWriter, r *http.Request) {
	caller, ok := h.peerCallerOf(w, r)
	if !ok {
		return
	}
	if h.recruitments == nil {
		httpError(w, http.StatusServiceUnavailable, "the door does not know its recruitments")
		return
	}
	var req bus.RecruitAskRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRecruitBody)).Decode(&req); err != nil {
		httpError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if msg := invalidRecruitAsk(req); msg != "" {
		httpError(w, http.StatusBadRequest, msg)
		return
	}
	js, ok := h.jetStreamFor(w)
	if !ok {
		return
	}
	thread, refusal := h.callerThread(r.Context(), js, caller,
		bus.PeerAskRequest{ThreadID: req.ThreadID, ConversationID: req.ConversationID})
	var person identity.Caller
	if refusal == nil {
		person, refusal = h.personOf(r.Context(), js, thread.conversation)
	}
	if refusal != nil {
		writeJSON(w, http.StatusForbidden, bus.RecruitAskResponse{Outcome: string(refusal.outcome), Reason: refusal.reason})
		return
	}
	h.publishAndAwait(w, r.Context(), caller, req, thread.conversation, digestOf(person.Principal.ID))
}

// publishAndAwait makes the request on the crew's recruit subject and waits for its final state.
func (h *Handler) publishAndAwait(
	w http.ResponseWriter, ctx context.Context, caller peerCaller, req bus.RecruitAskRequest,
	conversation, requesterHash string,
) {
	id, err := newRequestID()
	if err != nil {
		httpError(w, http.StatusServiceUnavailable, "could not make a request id")
		return
	}
	memory := bus.RecruitRequestMemory(req.Memory)
	body := bus.RecruitRequest{
		RequestID: id, ThreadID: req.ThreadID, ConversationID: conversation, Scope: bus.RecruitRequestScope(req.Scope),
		Templates: req.Templates, Definition: req.Definition, Purpose: strings.TrimSpace(req.Purpose),
		RequesterHash: requesterHash, Memory: memory,
	}
	data, err := json.Marshal(body)
	if err != nil {
		httpError(w, http.StatusServiceUnavailable, "could not make the request")
		return
	}
	subject := mesh.Identity{Namespace: caller.scope.Namespace, Crew: caller.scope.Crew}.RecruitSubject()
	if err := h.natsClient.Publish(ctx, subject, data); err != nil {
		handlerLog.Error(err, "Could not publish a request for help", "crew", caller.scope.Crew)
		httpError(w, http.StatusServiceUnavailable, "could not publish the request")
		return
	}
	writeJSON(w, http.StatusOK, h.awaitRecruitment(ctx, bus.RecruitmentName(caller.scope.Crew, id), id))
}

// awaitRecruitment waits for the Recruitment to reach a final state, which ends the call: it reads the state at
// the start and again at each change the store reports. The request is recorded by the operator, so a record not
// found yet is a state to wait on. The safety net, or the caller going away, ends the wait with the phase it had
// reached. A store that cannot say when a Recruitment changes is read once.
func (h *Handler) awaitRecruitment(ctx context.Context, name, requestID string) bus.RecruitAskResponse {
	ctx, cancel := context.WithTimeout(ctx, recruitSafetyNet)
	defer cancel()
	out := bus.RecruitAskResponse{Outcome: outcomePending, RequestID: requestID}
	seen := false
	watcher, ok := h.recruitments.(RecruitmentWatcher)
	if !ok {
		h.readRecruitment(ctx, name, &out, &seen)
		return out
	}
	changes, err := watcher.Changes(ctx, name)
	if err != nil {
		handlerLog.Error(err, "Could not watch a Recruitment", "recruitment", name)
		out.Reason = "the door could not watch the request: it may still complete"
		return out
	}
	for {
		if h.readRecruitment(ctx, name, &out, &seen) {
			return out
		}
		select {
		case <-ctx.Done():
			out.Reason = "the request had no final state when the wait ended: it may still complete"
			return out
		case _, open := <-changes:
			if !open {
				out.Reason = "the request had no final state when the watch ended: it may still complete"
				return out
			}
		}
	}
}

// readRecruitment records the Recruitment's state in out, and reports whether it is a final one. seen says the
// record has been read before: a record that is gone after that was removed with its ended conversation, which is
// a final state.
func (h *Handler) readRecruitment(ctx context.Context, name string, out *bus.RecruitAskResponse, seen *bool) bool {
	rec, err := h.recruitments.Get(ctx, name)
	if errors.Is(err, ErrRecruitmentNotFound) && *seen {
		out.Outcome, out.Reason = outcomeEnded, "the request's record is gone, so its conversation ended"
		return true
	}
	if err != nil {
		return false
	}
	*seen = true
	out.Outcome, out.Reason, out.Crew, out.Agents = rec.Phase, rec.Reason, rec.SubCrew, rec.Agents
	if rec.Message != "" && (rec.Phase == "Refused" || rec.Phase == "Failed") {
		out.Reason = rec.Reason + ": " + rec.Message
	}
	return finalRecruitPhases[rec.Phase]
}
