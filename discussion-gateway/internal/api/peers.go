package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/kubemoot/kubemoot/operator/pkg/bus"
	"github.com/kubemoot/kubemoot/operator/pkg/identity"
	"github.com/kubemoot/kubemoot/operator/pkg/lineage"
	"github.com/kubemoot/kubemoot/operator/pkg/peerpolicy"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/kubemoot/kubemoot/discussion-gateway/internal/crewscope"
)

// A crew reaches another crew of its Moot only through this door, as a tool call that carries the
// calling crew's own audience-bound ServiceAccount token. The door decides the call from what it
// holds and never from what the caller says: the person is the conversation's owner, the lineage is its
// own record, and the callee's asker rule is the one a direct ask meets, applied to that person.

// maxPeerBody bounds a peer call's body, which is a question and three names.
const maxPeerBody = 64 << 10

// maxAskers bounds how many conversations' askers the door keeps standing for. The oldest is dropped when
// a new one needs room: a bound on memory, never a time.
const maxAskers = 4096

// The reasons a refusal gives, which the caller reads as the content of its peer_answer.
const (
	reasonPolicyOff    = "peer calls are not allowed here: the Moot's policy does not list this pair of crews"
	reasonNoThread     = "the calling thread is not an open thread of the calling crew"
	reasonConversation = "the call names a conversation that is not the thread's"
	reasonNoOwner      = "the conversation has no recorded owner to ask on behalf of"
	reasonNoStanding   = "the door does not hold the person's standing for this conversation, so it cannot check access"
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
}

// peerSupport is what a door keeps to make and follow peer calls.
type peerSupport struct {
	settings PeerSettings
	askers   *askerBook
}

// WithPeers makes the door answer calls between crews. Without it POST /api/v1/peers/ask refuses, so a
// door that was not set up for peers allows none.
func (h *Handler) WithPeers(s PeerSettings) *Handler {
	h.peers = &peerSupport{settings: s, askers: newAskerBook(maxAskers)}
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

// askerBook keeps, for each conversation, who the verified person was when they last asked, so a call
// another crew makes for them is checked against the same rules as their own ask. It is memory only and
// holds no token: a door that restarted has no standing for a conversation and refuses the call, which
// fails closed.
type askerBook struct {
	mu    sync.Mutex
	max   int
	byID  map[string]identity.Identity
	order []string
}

func newAskerBook(limit int) *askerBook {
	return &askerBook{max: limit, byID: map[string]identity.Identity{}}
}

// remember keeps the identity for the conversation, without the credential it was verified with.
func (b *askerBook) remember(conversation string, id *identity.Identity) {
	if id == nil {
		return
	}
	held := *id
	held.Credential = identity.Credential{}
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.byID[conversation]; !ok {
		b.order = append(b.order, conversation)
		for len(b.order) > b.max {
			delete(b.byID, b.order[0])
			b.order = b.order[1:]
		}
	}
	b.byID[conversation] = held
}

// get is the identity kept for the conversation.
func (b *askerBook) get(conversation string) (*identity.Identity, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	id, ok := b.byID[conversation]
	if !ok {
		return nil, false
	}
	return &id, true
}

// rememberAsker is called when a person's question is queued.
func (h *Handler) rememberAsker(r *http.Request, conversationID string) {
	if h.peers == nil || !h.enforcing() {
		return
	}
	h.peers.askers.remember(conversationID, callerOf(r).Identity)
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
	case req.ConversationID != "" && !validConversationID(req.ConversationID):
		return errInvalidConversationID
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

// peerDecision is a call the door admitted, with what following it needs.
type peerDecision struct {
	rec lineage.Record
}

// decidePeerCall runs the checks in order and returns the admitted call, or the first refusal: the Moot's
// policy, the calling thread, the person's access to the callee, then the lineage's limits. The decision
// comes back with a refusal and names the calling thread when it was found, so the refusal is answered in it.
func (h *Handler) decidePeerCall(
	ctx context.Context, js jetstream.JetStream, caller peerCaller, req bus.PeerAskRequest,
) (*peerDecision, *peerRefusal) {
	policy := h.peers.policy()
	thread, threadRefusal := h.callerThread(ctx, js, caller, req)
	d := &peerDecision{rec: lineage.Record{
		Conversation: thread.conversation, CallerCrew: caller.scope.Crew, CalleeCrew: req.Callee}}
	if thread.open() {
		d.rec.CallerThread, d.rec.CallerChannel = thread.id, thread.channel
	}
	if !policy.Allows(caller.scope.Crew, req.Callee) {
		return d, refused(reasonPolicyOff)
	}
	if threadRefusal != nil {
		return d, threadRefusal
	}
	if refusal := h.personMayAsk(ctx, js, d.rec, req.Callee); refusal != nil {
		return d, refusal
	}
	if refusal := h.calleeAvailable(ctx, req.Callee); refusal != nil {
		return d, refusal
	}
	store, err := h.lineageStore(ctx, js)
	if err != nil {
		return d, &peerRefusal{outcome: bus.PeerAskResponseOutcomeRefused, reason: reasonCheck}
	}
	if refusal := h.admitByLineage(ctx, store, d, policy); refusal != nil {
		return d, refusal
	}
	if err := h.startPeerCall(ctx, js, store, d, req.Question); err != nil {
		handlerLog.Error(err, "Could not start a peer call", "caller", caller.scope.Crew, "callee", req.Callee)
		return d, &peerRefusal{outcome: bus.PeerAskResponseOutcomeRefused, reason: reasonCheck}
	}
	return d, nil
}

// callerThread reads the calling thread from the caller crew's own discussion stream: it must exist, be open
// and belong to the conversation the body names, when it names one.
func (h *Handler) callerThread(
	ctx context.Context, js jetstream.JetStream, caller peerCaller, req bus.PeerAskRequest,
) (peerThread, *peerRefusal) {
	thread, err := readPeerThread(ctx, js, caller.scope, req.ThreadID)
	switch {
	case err != nil:
		handlerLog.Error(err, "Could not read the calling thread", "crew", caller.scope.Crew)
		return thread, refused(reasonCheck)
	case !thread.found || thread.closed:
		return thread, refused(reasonNoThread)
	case req.ConversationID != "" && req.ConversationID != thread.conversation:
		return thread, refused(reasonConversation)
	}
	return thread, nil
}

// personMayAsk applies the callee's asker rule to the person the conversation belongs to, with the function
// a direct ask meets. The caller never names the person: the owner comes from the door's own record, and
// the person's standing from what the door verified when they asked.
func (h *Handler) personMayAsk(
	ctx context.Context, js jetstream.JetStream, rec lineage.Record, callee string,
) *peerRefusal {
	caller, refusal := h.personOf(ctx, js, rec.Conversation)
	if refusal != nil {
		return refusal
	}
	err := h.admits(ctx, callee, caller)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, errCrewUnavailable):
		return &peerRefusal{outcome: bus.PeerAskResponseOutcomeUnavailable, reason: reasonNotServed}
	case errors.Is(err, identity.ErrForbidden):
		return refused(reasonPerson)
	}
	handlerLog.Error(err, "Could not check whether the person may ask the callee", "callee", callee)
	return refused(reasonCheck)
}

// personOf is the person the conversation belongs to as a caller the checks can be applied to: the
// anonymous caller on a door that verifies no one, else the conversation's owner with the standing the
// door kept.
func (h *Handler) personOf(
	ctx context.Context, js jetstream.JetStream, conversation string,
) (identity.Caller, *peerRefusal) {
	if !h.enforcing() {
		return identity.Caller{}, nil
	}
	kv, err := js.KeyValue(ctx, bus.ConversationOwnersBucket)
	if err != nil {
		return identity.Caller{}, refused(reasonCheck)
	}
	owner, found, err := ownerStore{kv: kv}.get(ctx, crewscope.Scope{Namespace: h.namespace}, conversation)
	switch {
	case err != nil:
		return identity.Caller{}, refused(reasonCheck)
	case !found:
		return identity.Caller{}, refused(reasonNoOwner)
	}
	id, ok := h.peers.askers.get(conversation)
	if !ok {
		return identity.Caller{}, refused(reasonNoStanding)
	}
	return identity.Caller{Principal: owner, Identity: id}, nil
}

// lineageStore is the door's lineage records, in the owner bucket it alone writes.
func (h *Handler) lineageStore(ctx context.Context, js jetstream.JetStream) (lineage.Store, error) {
	kv, err := js.KeyValue(ctx, bus.ConversationOwnersBucket)
	if err != nil {
		return nil, err
	}
	return lineage.KV{Bucket: kv}, nil
}

// admitByLineage decides depth, a repeat of the callee and the thread's number of calls from the door's own
// records, and fills the admitted call's chain and depth.
func (h *Handler) admitByLineage(
	ctx context.Context, store lineage.Store, d *peerDecision, policy peerpolicy.Policy,
) *peerRefusal {
	records, err := store.Of(ctx, d.rec.Conversation)
	if err != nil {
		handlerLog.Error(err, "Could not read the lineage of a conversation")
		return refused(reasonCheck)
	}
	lim := lineage.Limits{MaxDepth: int(policy.MaxDepth), MaxCallsPerThread: int(policy.MaxCallsPerThread)}
	callee := lineage.Hop{Crew: d.rec.CalleeCrew}
	chain, depth, err := lineage.Extend(records, d.rec.CallerCrew, d.rec.CallerThread, callee, lim)
	if err != nil {
		return refused(err.Error())
	}
	d.rec.Chain, d.rec.Depth = chain, depth
	return nil
}

// startPeerCall writes the record, follows both threads, and queues the callee's question. The followers
// and the record exist before the question does, so the callee's thread_start cannot be missed.
func (h *Handler) startPeerCall(
	ctx context.Context, js jetstream.JetStream, store lineage.Store, d *peerDecision, question string,
) error {
	d.rec.RequestID = uuid.New().String()
	call := newPeerCall(d.rec, peerWorld{h: h, store: store})
	follow, err := h.followPeerCall(ctx, js, call, false)
	if err != nil {
		return err
	}
	if err := store.Put(ctx, d.rec); err != nil {
		follow()
		return err
	}
	if err := h.queuePeerRequest(ctx, d.rec, question); err != nil {
		follow()
		return err
	}
	return nil
}

// calleeAvailable is nil when the callee crew is served and ready now. A crew that is not ready is
// unavailable: the door says so, and the caller answers best effort, with no timer deciding it.
func (h *Handler) calleeAvailable(ctx context.Context, crew string) *peerRefusal {
	if h.crews == nil {
		return nil
	}
	c, err := h.crews.Get(ctx, crew)
	switch {
	case errors.Is(err, ErrCrewNotFound):
		return &peerRefusal{outcome: bus.PeerAskResponseOutcomeUnavailable, reason: reasonNotServed}
	case err != nil:
		return refused(reasonCheck)
	case !c.Enabled:
		return &peerRefusal{outcome: bus.PeerAskResponseOutcomeUnavailable, reason: reasonNotServed}
	case !c.Ready:
		return &peerRefusal{outcome: bus.PeerAskResponseOutcomeUnavailable, reason: reasonNotReady}
	}
	return nil
}

// queuePeerRequest publishes the callee's question, the door being the only publisher of a crew's request
// subject. The principal is the conversation's owner, so the callee runs as the person who asked the
// caller.
func (h *Handler) queuePeerRequest(ctx context.Context, rec lineage.Record, question string) error {
	scope, err := crewscope.New(h.namespace, rec.CalleeCrew)
	if err != nil {
		return err
	}
	owner, err := h.ownerOf(ctx, rec.Conversation)
	if err != nil {
		return err
	}
	body, err := json.Marshal(bus.DiscussionRequest{
		Message: question, ConversationID: rec.Conversation, Namespace: scope.Namespace, Crew: scope.Crew,
		Timestamp: time.Now().UTC().Format(time.RFC3339), UseRag: true, UseTools: true,
		Principal: owner, RequestID: rec.RequestID, CallerCrew: rec.CallerCrew,
	})
	if err != nil {
		return err
	}
	pub, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return h.natsClient.Publish(pub, scope.RequestSubject(), body)
}

// ownerOf is the principal the callee's request is made for, with the assertion the Moot's store checks. A
// door that verifies no one has none.
func (h *Handler) ownerOf(ctx context.Context, conversation string) (*bus.Principal, error) {
	if !h.enforcing() {
		return nil, nil
	}
	js, err := h.natsClient.JetStream()
	if err != nil {
		return nil, err
	}
	kv, err := js.KeyValue(ctx, bus.ConversationOwnersBucket)
	if err != nil {
		return nil, err
	}
	owner, found, err := ownerStore{kv: kv}.get(ctx, crewscope.Scope{Namespace: h.namespace}, conversation)
	if err != nil || !found {
		return nil, errors.Join(err, errors.New(reasonNoOwner))
	}
	owner.Assertion = h.assertionFor(owner, conversation)
	return &owner, nil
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
