package api

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/kubemoot/kubemoot/operator/pkg/bus"
	"github.com/kubemoot/kubemoot/operator/pkg/identity"
	"github.com/kubemoot/kubemoot/operator/pkg/lineage"
	"github.com/kubemoot/kubemoot/operator/pkg/peerpolicy"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/kubemoot/kubemoot/discussion-gateway/internal/crewscope"
)

// peerDecision is a call the door is deciding, and once admitted what following it needs.
type peerDecision struct {
	rec lineage.Record
	// policy is the policy the call was decided under, whose limits claim its slot.
	policy peerpolicy.Policy
	// incognito is the conversation's flag, which the callee inherits.
	incognito bool
}

// decidePeerCall runs the checks in order and returns the admitted call, or the first refusal: the Moot's
// policy, the calling thread, the person's access to the callee, then the lineage's limits. The decision
// comes back with a refusal and names the calling thread when it was found, so the refusal is answered in it.
func (h *Handler) decidePeerCall(
	ctx context.Context, js jetstream.JetStream, caller peerCaller, req bus.PeerAskRequest,
) (*peerDecision, *peerRefusal) {
	d := &peerDecision{policy: h.peers.policy()}
	if refusal := h.checkThreadAndPolicy(ctx, js, d, caller, req); refusal != nil {
		return d, refusal
	}
	if refusal := h.checkCallee(ctx, js, d, req.Callee); refusal != nil {
		return d, refusal
	}
	if refusal := h.admit(ctx, js, d, req.Question); refusal != nil {
		return d, refusal
	}
	return d, nil
}

// checkThreadAndPolicy reads the calling thread into the decision and refuses a pair the policy does not list,
// a thread that is not open on the caller's crew, and a conversation the body names other than the thread's.
func (h *Handler) checkThreadAndPolicy(
	ctx context.Context, js jetstream.JetStream, d *peerDecision, caller peerCaller, req bus.PeerAskRequest,
) *peerRefusal {
	thread, threadRefusal := h.callerThread(ctx, js, caller, req)
	d.rec = lineage.Record{Conversation: thread.conversation, CallerCrew: caller.scope.Crew, CalleeCrew: req.Callee}
	if thread.open() {
		d.rec.CallerThread, d.rec.CallerChannel = thread.id, thread.channel
	}
	if !d.policy.Allows(caller.scope.Crew, req.Callee) && !h.isOwnSubcrew(ctx, caller.scope.Crew, req) {
		return refused(reasonPolicyOff)
	}
	return threadRefusal
}

// checkCallee applies the callee's asker rule to the conversation's person, and asks whether the callee is served. A
// person the door holds only as a record after a restart has no identity to check, so a resumed standing never does
// less than the live one: it reaches only a callee whose rule needs no identity. The conversation's incognito flag
// comes from the same standing; a standing that cannot be read refuses.
func (h *Handler) checkCallee(
	ctx context.Context, js jetstream.JetStream, d *peerDecision, callee string,
) *peerRefusal {
	caller, refusal := h.personOf(ctx, js, d.rec.Conversation)
	if refusal != nil {
		return refusal
	}
	held, refusal := h.standingOf(ctx, caller.Principal.ID, d.rec.Conversation)
	if refusal != nil {
		return refusal
	}
	d.incognito = held.incognito
	if held.resumed && h.enforcing() {
		if refusal := h.resumedMayCall(ctx, callee); refusal != nil {
			return refusal
		}
	} else if refusal := h.personMayAsk(ctx, callee, caller); refusal != nil {
		return refusal
	}
	return h.calleeAvailable(ctx, callee)
}

// resumedMayCall is nil when the callee's own rule admits any asker, which a standing with no identity can pass. A
// callee that restricts who may ask it refuses, with the no-standing reason: the person's next question brings a
// fresh token and the call is checked in full.
func (h *Handler) resumedMayCall(ctx context.Context, callee string) *peerRefusal {
	if h.crews == nil {
		return nil
	}
	crew, err := h.crews.Get(ctx, callee)
	switch {
	case errors.Is(err, ErrCrewNotFound):
		return nil // calleeAvailable says so
	case err != nil:
		handlerLog.Error(err, "Could not read the callee's asker rule", "callee", callee)
		return refused(reasonCheck)
	case !crew.Restrict.Empty():
		return refused(reasonNoStanding)
	}
	return nil
}

// admit checks the lineage's limits and claims the call's slot, which is the one atomic step: the slot is
// created in the bucket, never overwritten, so calls racing on one thread, in this door or another, cannot
// pass the limit. Followers are made before the callee's question is queued, so its thread_start is not missed.
func (h *Handler) admit(ctx context.Context, js jetstream.JetStream, d *peerDecision, question string) *peerRefusal {
	store, err := h.lineageStore(ctx, js)
	if err != nil {
		return refused(reasonCheck)
	}
	if refusal := h.admitByLineage(ctx, store, d); refusal != nil {
		return refusal
	}
	err = h.startPeerCall(ctx, js, store, d, question)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, lineage.ErrCallLimit):
		return refused(err.Error())
	}
	handlerLog.Error(err, "Could not start a peer call", "caller", d.rec.CallerCrew, "callee", d.rec.CalleeCrew)
	return refused(reasonCheck)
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
func (h *Handler) personMayAsk(ctx context.Context, callee string, caller identity.Caller) *peerRefusal {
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

// personOf is the person the conversation belongs to as a caller the checks can be applied to: the anonymous caller
// on a door that verifies no one, else the conversation's owner with the standing the door kept. A person the door
// holds only as a record after a restart has no identity: the caller carries the principal alone.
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
	held, refusal := h.standingOf(ctx, owner.ID, conversation)
	switch {
	case refusal != nil:
		return identity.Caller{}, refusal
	case held.resumed:
		return identity.Caller{Principal: owner}, nil
	}
	return identity.Caller{Principal: owner, Identity: &held.id}, nil
}

// lineageStore is the door's lineage records, in the owner bucket it alone writes.
func (h *Handler) lineageStore(ctx context.Context, js jetstream.JetStream) (lineage.Store, error) {
	kv, err := js.KeyValue(ctx, bus.ConversationOwnersBucket)
	if err != nil {
		return nil, err
	}
	return lineage.KV{Bucket: kv}, nil
}

// admitByLineage decides depth and a repeat of the callee from the door's own records, and fills the chain and
// depth of the call. The number of calls of the thread is checked here too, so a plain refusal comes before
// any write, and decided again, atomically, by the claim of the slot.
func (h *Handler) admitByLineage(ctx context.Context, store lineage.Store, d *peerDecision) *peerRefusal {
	records, err := store.Of(ctx, d.rec.Conversation)
	if err != nil {
		handlerLog.Error(err, "Could not read the lineage of a conversation")
		return refused(reasonCheck)
	}
	lim := lineage.Limits{MaxDepth: int(d.policy.MaxDepth), MaxCallsPerThread: int(d.policy.MaxCallsPerThread)}
	callee := lineage.Hop{Crew: d.rec.CalleeCrew}
	chain, depth, err := lineage.Extend(records, d.rec.CallerCrew, d.rec.CallerThread, callee, lim)
	if err != nil {
		return refused(err.Error())
	}
	d.rec.Chain, d.rec.Depth = chain, depth
	return nil
}

// startPeerCall claims the call's slot, follows both threads, and queues the callee's question. The slot and the
// followers exist before the question does, so the callee's thread_start cannot be missed. A call that cannot be
// started after its slot was claimed is recorded failed, so its slot stays spent.
func (h *Handler) startPeerCall(
	ctx context.Context, js jetstream.JetStream, store lineage.Store, d *peerDecision, question string,
) error {
	rec, err := lineage.Claim(ctx, store, d.rec, int(d.policy.MaxCallsPerThread))
	if err != nil {
		return err
	}
	d.rec = rec
	call := newPeerCall(rec, peerWorld{h: h, store: store})
	follow, err := h.followPeerCall(ctx, js, call, false)
	if err == nil {
		err = h.beginPeerCall(ctx, call.fx, rec, question, d)
		if err != nil {
			follow()
		}
	}
	if err != nil {
		rec.Outcome = lineage.OutcomeFailed
		_ = store.Put(ctx, rec)
	}
	return err
}

// beginPeerCall tells the caller's thread the call began, then queues the callee's question. The caller's
// coordinator holds its thread open from the first message until the call's outcome, so the first goes before
// the second, and a call that cannot be queued is ended in the caller's thread as well.
func (h *Handler) beginPeerCall(
	ctx context.Context, fx peerEffects, rec lineage.Record, question string, d *peerDecision,
) error {
	if err := fx.answerCaller(ctx, rec, outcomeCalling, contentCalling); err != nil {
		return err
	}
	if err := h.queuePeerRequest(ctx, d, question); err != nil {
		_ = fx.answerCaller(ctx, rec, string(lineage.OutcomeFailed), contentNotQueued)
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
func (h *Handler) queuePeerRequest(ctx context.Context, d *peerDecision, question string) error {
	rec := d.rec
	scope, err := crewscope.New(h.namespace, rec.CalleeCrew)
	if err != nil {
		return err
	}
	owner, err := h.ownerOf(ctx, rec.Conversation, d.incognito)
	if err != nil {
		return err
	}
	body, err := json.Marshal(bus.DiscussionRequest{
		Message: question, ConversationID: rec.Conversation, Namespace: scope.Namespace, Crew: scope.Crew,
		Timestamp: time.Now().UTC().Format(time.RFC3339), UseRag: true, UseTools: true,
		Principal: owner, RequestID: rec.RequestID, CallerCrew: rec.CallerCrew, Incognito: d.incognito,
	})
	if err != nil {
		return err
	}
	pub, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return h.natsClient.Publish(pub, scope.RequestSubject(), body)
}

// ownerOf is the principal the callee's request is made for, with the assertion the Moot's store checks. A
// door that verifies no one has none. An incognito conversation's callee gets no assertion, so its runtime has no
// person scope and reads and writes nothing about the person in memory.
func (h *Handler) ownerOf(ctx context.Context, conversation string, incognito bool) (*bus.Principal, error) {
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
	if !incognito {
		owner.Assertion = h.assertionFor(owner, conversation)
	}
	return &owner, nil
}
