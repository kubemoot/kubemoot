package api

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/kubemoot/kubemoot/operator/pkg/bus"
	"github.com/kubemoot/kubemoot/operator/pkg/identity"
	"github.com/kubemoot/kubemoot/operator/pkg/lineage"
	"github.com/kubemoot/kubemoot/operator/pkg/peerpolicy"

	"github.com/kubemoot/kubemoot/discussion-gateway/internal/crewscope"
)

// A crew reaches another crew of its Moot only through this door, as a tool call that carries the
// calling crew's own audience-bound ServiceAccount token. The door decides the call from what it
// holds and never from what the caller says: the person is the conversation's owner, the lineage is its
// own record, and the callee's asker rule is the one a direct ask meets, applied to that person.

// maxPeerBody bounds a peer call's body, which is a question and three names.
const maxPeerBody = 64 << 10

// The reasons a refusal gives, which the caller reads as the content of its peer_answer.
const (
	reasonPolicyOff    = "peer calls are not allowed here: the Moot's policy does not list this pair of crews"
	reasonNoThread     = "the calling thread is not an open thread of the calling crew"
	reasonConversation = "the call names a conversation that is not the thread's"
	reasonNoOwner      = "the conversation has no recorded owner to ask on behalf of"
	reasonNoStanding   = "the door does not hold the person's standing for this conversation, so it cannot check access"
	reasonRevoked      = "the person who asked no longer has access to the crew they asked"
	reasonPerson       = "the person who asked may not ask that crew"
	reasonNotServed    = "that crew does not exist or is not served"
	reasonNotReady     = "that crew is not ready"
	reasonCheck        = "the call could not be checked; try again"
)

// PeerVerifier checks the token a crew presents to call another crew. Its audience is
// identity.PeerAudience: a token minted for any other audience is not accepted.
type PeerVerifier interface {
	Review(ctx context.Context, token string) (*identity.Identity, error)
}

// PeerSettings turn peer calls on for a door.
type PeerSettings struct {
	// PolicyFile is the file the operator writes the Moot's policy to, read again for every call. A file
	// that is missing or unreadable allows no call.
	PolicyFile string
	// Verifier checks the calling crew's token. Nil refuses every call.
	Verifier PeerVerifier
	// Standing opens the store of standing records; nil means the owner bucket.
	Standing StandingSource
	// Now is the time a token's expiry is compared with; nil means the wall clock.
	Now func() time.Time
}

// peerSupport is what a door keeps to make and follow peer calls.
type peerSupport struct {
	settings PeerSettings
	askers   *askerBook
	// watchMu guards follows, and every write that ends or begins a standing, so a conversation's record is
	// never deleted by an end that a later question has outdated. It is taken before any watch's own lock.
	watchMu sync.Mutex
	// follows are the consumers that follow the threads of the conversations whose standing is kept, by crew.
	follows map[string]*crewFollow
}

// clock is the time a token's expiry is compared with.
func (p *peerSupport) clock() time.Time {
	if p.settings.Now != nil {
		return p.settings.Now()
	}
	return time.Now()
}

// WithPeers makes the door answer calls between crews. Without it POST /api/v1/peers/ask refuses, so a
// door that was not set up for peers allows none.
func (h *Handler) WithPeers(s PeerSettings) *Handler {
	h.peers = &peerSupport{settings: s, askers: newAskerBook(maxAskers), follows: map[string]*crewFollow{}}
	return h
}

// policy is the policy in force now: read for every call, so an edit takes effect on the next one and
// stops nothing that runs. Anything but a policy that reads cleanly allows no call.
func (p *peerSupport) policy() peerpolicy.Policy {
	if p == nil || p.settings.PolicyFile == "" {
		return peerpolicy.Default()
	}
	data, err := os.ReadFile(p.settings.PolicyFile)
	if err != nil {
		return peerpolicy.Default()
	}
	policy, err := peerpolicy.Parse(data)
	if err != nil {
		handlerLog.Info("The peer policy cannot be read; no call is allowed")
		return peerpolicy.Default()
	}
	return policy
}

// peerRefusal is why the door will not make a call. outcome is the answer's outcome.
type peerRefusal struct {
	outcome bus.PeerAskResponseOutcome
	reason  string
}

func refused(reason string) *peerRefusal {
	return &peerRefusal{outcome: bus.PeerAskResponseOutcomeRefused, reason: reason}
}

// peerCaller is the verified crew that is calling.
type peerCaller struct {
	scope crewscope.Scope
}

// peerAsk answers POST /api/v1/peers/ask. A caller that cannot be identified as a crew is refused with
// an HTTP status, since there is no thread to answer into; from the thread on, every refusal is also a
// peer_answer message in the caller's thread.
func (h *Handler) peerAsk(w http.ResponseWriter, r *http.Request) {
	caller, ok := h.peerCallerOf(w, r)
	if !ok {
		return
	}
	var req bus.PeerAskRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxPeerBody)).Decode(&req); err != nil {
		httpError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if msg := invalidPeerAsk(req); msg != "" {
		httpError(w, http.StatusBadRequest, msg)
		return
	}
	js, ok := h.jetStreamFor(w)
	if !ok {
		return
	}
	call, refusal := h.decidePeerCall(r.Context(), js, caller, req)
	if refusal != nil {
		h.answerPeerRefusal(w, r.Context(), call, req, refusal)
		return
	}
	writeJSON(w, http.StatusAccepted, bus.PeerAskResponse{
		Outcome: bus.PeerAskResponseOutcomeAccepted, RequestID: call.rec.RequestID})
}

// invalidPeerAsk is why a body cannot be a call, or "".
func invalidPeerAsk(req bus.PeerAskRequest) string {
	switch {
	case strings.TrimSpace(req.Question) == "":
		return "question is required"
	case !threadToken(req.ThreadID):
		return "threadId is not a thread id"
	case !validConversationID(req.ConversationID):
		return "conversationId is required: the conversation the calling thread belongs to"
	}
	if _, err := crewscope.New("ns", req.Callee); err != nil {
		return "callee is not a crew name"
	}
	return ""
}

// peerCallerOf verifies the token and names the crew whose agents it belongs to, answering the refusal
// itself. The crew is the one the verified ServiceAccount is the agents' account of, never one the body names.
func (h *Handler) peerCallerOf(w http.ResponseWriter, r *http.Request) (peerCaller, bool) {
	if h.peers == nil || h.peers.settings.Verifier == nil {
		httpError(w, http.StatusServiceUnavailable, "this door does not answer calls between crews")
		return peerCaller{}, false
	}
	id, err := h.peers.settings.Verifier.Review(r.Context(), identity.BearerToken(r))
	if err != nil {
		refuse(w, err)
		return peerCaller{}, false
	}
	crew, ok := id.AgentCrew(h.namespace)
	if !ok {
		httpError(w, http.StatusForbidden, "only a crew's agents may call another crew")
		return peerCaller{}, false
	}
	scope, err := crewscope.New(h.namespace, crew)
	if err != nil {
		httpError(w, http.StatusForbidden, "only a crew's agents may call another crew")
		return peerCaller{}, false
	}
	return peerCaller{scope: scope}, true
}

// answerPeerRefusal answers an HTTP caller and, when the calling thread is known, puts the refusal into it
// as a peer_answer, so the crew reads it as a message and answers best effort around it.
func (h *Handler) answerPeerRefusal(
	w http.ResponseWriter, ctx context.Context, d *peerDecision, req bus.PeerAskRequest, refusal *peerRefusal,
) {
	if d != nil && d.rec.CallerThread != "" {
		world := peerWorld{h: h}
		outcome := lineage.OutcomeRefused
		if refusal.outcome == bus.PeerAskResponseOutcomeUnavailable {
			outcome = lineage.OutcomeUnavailable
		}
		if err := world.answerCaller(ctx, d.rec, outcome, refusal.reason); err != nil {
			handlerLog.Error(err, "Could not put a refusal into the calling thread", "callee", req.Callee)
		}
	}
	status := http.StatusForbidden
	if refusal.reason == reasonCheck {
		status = http.StatusServiceUnavailable
	}
	writeJSON(w, status, bus.PeerAskResponse{Outcome: refusal.outcome, Reason: refusal.reason})
}
