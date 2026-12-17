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
// the door never creates one. The call returns as soon as the Recruitment's record exists, with its state: a final
// phase in full, any other as pending with its phase and the request id, which the caller presents to read the
// request again. Nothing holds a call open while a request waits on a person or on pods.

// reasonNoSuchRequest is the reason of a read that names no request of the caller's crew.
const reasonNoSuchRequest = "no such request: this crew and person made none, or its conversation ended"

const (
	maxRecruitBody  = 16 << 10
	maxPurposeChars = 512
	// recruitSafetyNet ends a wait for a record that never appears. The normal end is the record. It stays below
	// the 30 s the gateway proxy gives a tool call, so the agent gets an answer and reads the request later by id.
	recruitSafetyNet = 20 * time.Second
	requestIDBytes   = 4

	// outcomePending is the outcome of an answer whose request is not final; its phase says where it stands. It is
	// not the phase Pending, which is the first phase a recorded request is in.
	outcomePending  = "pending"
	outcomeNotFound = "NotFound"

	recruitPhasePending  = "Pending"
	recruitPhaseRefused  = "Refused"
	recruitPhaseFailed   = "Failed"
	recruitPhaseRetired  = "Retired"
	recruitPhasePromoted = "Promoted"
	// recruitPhaseUnrecorded is the phase of a request whose record did not exist when the wait ended: it was
	// published, and the agent reads it again by its id and does not publish another.
	recruitPhaseUnrecorded = "Unrecorded"

	recruitScopeAgent = "agent"
	recruitScopeCrew  = "crew"
	memoryMoot        = "moot"
	memoryCrew        = "crew-only"
)

// finalRecruitPhases are the phases a request_help call returns on.
var finalRecruitPhases = map[string]bool{
	recruitPhaseReady: true, recruitPhaseRefused: true, recruitPhaseFailed: true,
	recruitPhaseRetired: true, recruitPhasePromoted: true,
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
	if req.RequestID != "" {
		h.readRequest(w, r, caller, req.RequestID)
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

// publishAndAwait makes the request on the crew's recruit subject and answers with the state its record has once
// it exists.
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
	writeJSON(w, http.StatusOK, h.awaitRecord(ctx, bus.RecruitmentName(caller.scope.Crew, id), id))
}

// readRequest answers a read of a request the calling crew and its person made before: the Recruitment's state
// now, with no waiting. The name is made from the caller's own crew, and the requester digest on the record must be
// the one derived from the conversation's person as the create path derives it. A request id that names no such
// request, or one of another crew or another person, gets the same answer.
func (h *Handler) readRequest(w http.ResponseWriter, r *http.Request, caller peerCaller, requestID string) {
	if !validRequestID(requestID) {
		httpError(w, http.StatusBadRequest, "requestId is not a request id")
		return
	}
	out := bus.RecruitAskResponse{RequestID: requestID}
	rec, err := h.recruitments.Get(r.Context(), bus.RecruitmentName(caller.scope.Crew, requestID))
	if err != nil && !errors.Is(err, ErrRecruitmentNotFound) {
		handlerLog.Error(err, "Could not read a Recruitment", "crew", caller.scope.Crew)
		httpError(w, http.StatusServiceUnavailable, "could not read the request")
		return
	}
	if err != nil || rec.Crew != caller.scope.Crew || !h.askedByPersonOf(r.Context(), rec) {
		out.Outcome, out.Reason = outcomeNotFound, reasonNoSuchRequest
		writeJSON(w, http.StatusNotFound, out)
		return
	}
	fillRecruitAnswer(&out, rec)
	writeJSON(w, http.StatusOK, out)
}

// askedByPersonOf is whether the person the record's conversation belongs to is the one who asked: the digest of the
// conversation's owner, derived as the create path derives it, equals the digest the request carries. A person that
// cannot be found or a check that cannot be made is a no.
func (h *Handler) askedByPersonOf(ctx context.Context, rec Recruitment) bool {
	js, err := h.natsClient.JetStream()
	if err != nil {
		return false
	}
	person, refusal := h.personOf(ctx, js, rec.ConversationID)
	return refusal == nil && digestOf(person.Principal.ID) == rec.RequesterHash
}

// validRequestID is whether s has the shape newRequestID makes.
func validRequestID(s string) bool {
	hexPart, ok := strings.CutPrefix(s, "req-")
	if !ok || len(hexPart) != 2*requestIDBytes {
		return false
	}
	_, err := hex.DecodeString(hexPart)
	return err == nil
}

// awaitRecord waits only until the Recruitment's record exists, which the operator makes from the published request,
// and answers with its state then: a final phase in full, any other as pending with its phase. The request id lets the
// caller read it again. A record not there yet is a state to wait on; the safety net, the caller going away, a watch
// that ends or cannot begin end that wait with the phase Unrecorded, so the caller reads the request by its id and
// never publishes a second one. A store that cannot say when a Recruitment changes is read once.
func (h *Handler) awaitRecord(ctx context.Context, name, requestID string) bus.RecruitAskResponse {
	ctx, cancel := context.WithTimeout(ctx, h.recordWait())
	defer cancel()
	out := bus.RecruitAskResponse{Outcome: outcomePending, Phase: recruitPhaseUnrecorded, RequestID: requestID}
	watcher, ok := h.recruitments.(RecruitmentWatcher)
	if !ok {
		h.recordedState(ctx, name, &out)
		return out
	}
	changes, err := watcher.Changes(ctx, name)
	if err != nil {
		handlerLog.Error(err, "Could not watch a Recruitment", "recruitment", name)
		return out
	}
	for {
		if h.recordedState(ctx, name, &out) {
			return out
		}
		select {
		case <-ctx.Done():
			return out
		case _, open := <-changes:
			if !open {
				return out
			}
		}
	}
}

// recordWait is how long the door waits for a record to exist: the safety net unless a test set another.
func (h *Handler) recordWait() time.Duration {
	if h.recordWaitFor > 0 {
		return h.recordWaitFor
	}
	return recruitSafetyNet
}

// recordedState puts the Recruitment's state in out and reports whether the record exists.
func (h *Handler) recordedState(ctx context.Context, name string, out *bus.RecruitAskResponse) bool {
	rec, err := h.recruitments.Get(ctx, name)
	if err != nil {
		return false
	}
	fillRecruitAnswer(out, rec)
	return true
}

// fillRecruitAnswer is the answer a Recruitment's state makes: a final phase is the outcome with its facts, any
// other is pending with its phase.
func fillRecruitAnswer(out *bus.RecruitAskResponse, rec Recruitment) {
	if !finalRecruitPhases[rec.Phase] {
		phase := rec.Phase
		if phase == "" {
			phase = recruitPhasePending
		}
		out.Outcome, out.Phase, out.Reason = outcomePending, phase, rec.Reason
		return
	}
	out.Outcome, out.Phase, out.Reason, out.Crew, out.Agents = rec.Phase, "", rec.Reason, rec.SubCrew, rec.Agents
	if rec.Message != "" && (rec.Phase == recruitPhaseRefused || rec.Phase == recruitPhaseFailed) {
		out.Reason = rec.Reason + ": " + rec.Message
	}
}
