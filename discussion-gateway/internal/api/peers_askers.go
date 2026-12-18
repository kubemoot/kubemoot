package api

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/kubemoot/kubemoot/operator/pkg/identity"

	"github.com/kubemoot/kubemoot/discussion-gateway/internal/crewscope"
)

// maxAskers bounds how many conversations' askers the door keeps in memory. When a new conversation needs
// room the oldest is dropped: a bound on memory, never a time. The standing of a conversation dropped this way, like
// every conversation after a restart, is read again from the owner bucket, where it lives as long as the
// conversation has an open thread (peers_standing.go).
const maxAskers = 4096

// asker is what the door keeps of a conversation's person: who they were when they last asked, and whether
// the conversation is incognito. The credential they were verified with is never kept.
type asker struct {
	id        identity.Identity
	incognito bool
	// crew is the crew the person asked, principalID the owner record's hash of them, and expires when the token they
	// asked with expires (zero when it names none).
	crew        string
	principalID string
	expires     time.Time
}

// askerBook keeps, for each conversation, its asker, so a call another crew makes for the person is checked
// against the same rules as their own ask. It holds no token. It is a cache of the standing records, which are
// the truth: a conversation it does not hold is read from the store, and when that cannot be read the call is
// refused, which fails closed.
type askerBook struct {
	mu    sync.Mutex
	max   int
	byID  map[string]asker
	order []string
}

func newAskerBook(limit int) *askerBook {
	return &askerBook{max: limit, byID: map[string]asker{}}
}

// remember keeps the asker for the conversation, without the credential the identity was verified with.
func (b *askerBook) remember(conversation string, a asker) {
	a.id.Credential = identity.Credential{}
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.byID[conversation]; !ok {
		b.order = append(b.order, conversation)
		for len(b.order) > b.max {
			delete(b.byID, b.order[0])
			b.order = b.order[1:]
		}
	}
	b.byID[conversation] = a
}

// forget drops the conversation's asker.
func (b *askerBook) forget(conversation string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.byID, conversation)
	for n, id := range b.order {
		if id == conversation {
			b.order = append(b.order[:n], b.order[n+1:]...)
			break
		}
	}
}

// get is the asker kept for the conversation.
func (b *askerBook) get(conversation string) (asker, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	a, ok := b.byID[conversation]
	return a, ok
}

// rememberAsker is called when a person's question is queued: the door keeps who asked, writes their standing
// to the owner bucket, and follows the crew's threads of the conversation until they have closed. A standing that
// cannot be written is logged and the question goes on: the person is still known in memory, and a restart then
// refuses a peer call for them until they ask again.
func (h *Handler) rememberAsker(r *http.Request, scope crewscope.Scope, conversationID string, incognito bool) {
	if h.peers == nil {
		return
	}
	caller := callerOf(r)
	a := asker{incognito: incognito, crew: scope.Crew, principalID: caller.Principal.ID}
	if caller.Identity != nil {
		a.id = *caller.Identity
		if end, ok := identity.TokenExpiry(identity.BearerToken(r)); ok {
			a.expires = end
		}
	}
	h.peers.askers.remember(conversationID, a)
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), ownerLookupTimeout)
	defer cancel()
	if err := h.saveStanding(ctx, conversationID, a); err != nil {
		handlerLog.Error(err, "Could not write the standing of a conversation", "crew", scope.Crew)
		return
	}
	h.watchStanding(ctx, scope, conversationID, true)
}

// saveStanding writes the asker's standing record.
func (h *Handler) saveStanding(ctx context.Context, conversation string, a asker) error {
	store, err := h.standings(ctx)
	if err != nil {
		return err
	}
	return store.Put(ctx, recordOf(conversation, a))
}

// dropStanding removes a conversation's standing from memory and from the owner bucket.
func (h *Handler) dropStanding(ctx context.Context, conversation string) {
	h.peers.askers.forget(conversation)
	store, err := h.standings(ctx)
	if err == nil {
		err = store.Delete(ctx, conversation)
	}
	if err != nil {
		handlerLog.Error(err, "Could not remove the standing of a conversation")
	}
}

// standingOf is the standing of the person the owner record names: the asker in memory, else the record in the
// owner bucket, which a restarted door reads. A record of another person than the owner is removed and not used. A
// token that has expired is no proof any more, so the person's access is checked again, and a person whose access
// ended is refused and their standing removed. A check that cannot be made refuses.
func (h *Handler) standingOf(ctx context.Context, owner string, conversation string) (asker, *peerRefusal) {
	a, ok := h.peers.askers.get(conversation)
	if !ok {
		var refusal *peerRefusal
		if a, refusal = h.loadStanding(ctx, conversation); refusal != nil {
			return asker{}, refusal
		}
	}
	if a.principalID != owner {
		h.dropStanding(ctx, conversation)
		return asker{}, refused(reasonNoStanding)
	}
	return a, h.recheckIfExpired(ctx, conversation, a)
}

// recheckIfExpired checks the person's access again when the token they asked with has expired.
func (h *Handler) recheckIfExpired(ctx context.Context, conversation string, a asker) *peerRefusal {
	if a.expires.IsZero() || h.peers.clock().Before(a.expires) {
		return nil
	}
	return h.recheckStanding(ctx, conversation, a)
}

// loadStanding reads the conversation's record and keeps its asker in memory.
func (h *Handler) loadStanding(ctx context.Context, conversation string) (asker, *peerRefusal) {
	store, err := h.standings(ctx)
	if err != nil {
		handlerLog.Error(err, "Could not open the standing records")
		return asker{}, refused(reasonCheck)
	}
	rec, found, err := store.Get(ctx, conversation)
	switch {
	case err != nil:
		handlerLog.Error(err, "Could not read the standing of a conversation")
		return asker{}, refused(reasonCheck)
	case !found:
		return asker{}, refused(reasonNoStanding)
	}
	a := rec.asker()
	h.peers.askers.remember(conversation, a)
	return a, nil
}

// recheckStanding asks the Moot's rule whether the person may still use the crew they asked, and ends the standing of
// one who may not.
func (h *Handler) recheckStanding(ctx context.Context, conversation string, a asker) *peerRefusal {
	err := h.mayUseCrewNamed(ctx, a.crew, identity.Caller{Identity: &a.id})
	switch {
	case err == nil:
		return nil
	case errors.Is(err, identity.ErrForbidden):
		h.dropStanding(ctx, conversation)
		return refused(reasonRevoked)
	}
	handlerLog.Error(err, "Could not check the person's access again", "crew", a.crew)
	return refused(reasonCheck)
}
