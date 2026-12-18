package api

import (
	"context"
	"errors"
	"fmt"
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
	// resumed says the asker was read from the owner bucket after a restart: it holds the hash and the expiry and no
	// identity, so the door cannot check the person's access and trusts the record until the expiry.
	resumed bool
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
	b.mu.Lock()
	defer b.mu.Unlock()
	b.rememberLocked(conversation, a)
}

// rememberLocked is remember with the book's lock held.
func (b *askerBook) rememberLocked(conversation string, a asker) {
	a.id.Credential = identity.Credential{}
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

// keepResumed adds an asker read from a record unless the conversation has a live asker, which knows more. Two resumed
// askers of one conversation (one record for each crew asked) become one: incognito if either was, and the later
// expiry.
func (b *askerBook) keepResumed(conversation string, a asker) {
	b.mu.Lock()
	defer b.mu.Unlock()
	held, ok := b.byID[conversation]
	if ok && !held.resumed {
		return
	}
	if ok {
		a.incognito = a.incognito || held.incognito
		if held.expires.After(a.expires) {
			a.expires = held.expires
		}
	}
	b.rememberLocked(conversation, a)
}

// get is the asker kept for the conversation.
func (b *askerBook) get(conversation string) (asker, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	a, ok := b.byID[conversation]
	return a, ok
}

// logStanding is the start of the lines the standing code logs for a store that failed.
const logStanding = "Could not %s the standing of a conversation"

// rememberAsker is called when a person's question is queued: the door keeps who asked, writes their standing
// to the owner bucket, and follows the crew's threads of the conversation until they have closed. A standing that
// cannot be written leaves the person unknown to the door, which refuses a peer call for them until they ask again;
// the question itself goes on.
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
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), ownerLookupTimeout)
	defer cancel()
	if err := h.admitStanding(ctx, scope, conversationID, a); err != nil {
		handlerLog.Error(err, "Could not keep the standing of a conversation", "crew", scope.Crew)
	}
}

// standingOf is the standing of the person the owner record names: the asker in memory, else the records in the
// owner bucket, which a restarted door reads. A record of another person than the owner is removed and not used. A
// standing that cannot be read or does not exist refuses, so a conversation is never taken for an ordinary one by a
// failed read.
func (h *Handler) standingOf(ctx context.Context, owner, conversation string) (asker, *peerRefusal) {
	a, ok := h.peers.askers.get(conversation)
	if !ok {
		var refusal *peerRefusal
		if a, refusal = h.loadStanding(ctx, owner, conversation); refusal != nil {
			return asker{}, refusal
		}
	}
	if a.principalID != owner {
		h.forgetStanding(ctx, conversation)
		return asker{}, refused(reasonNoStanding)
	}
	return a, h.checkStanding(ctx, conversation, a)
}

// checkStanding is the one check of a standing against the token's expiry. A live standing, which holds the person's
// identity, is checked again when the token has expired, and a person whose access ended is refused and forgotten. A
// resumed standing holds no identity: it stands until the stored expiry, and from then on, or when it has none, the
// door refuses and removes it, and the person's next question brings a fresh token.
func (h *Handler) checkStanding(ctx context.Context, conversation string, a asker) *peerRefusal {
	expired := (a.resumed && a.expires.IsZero()) || (!a.expires.IsZero() && !h.peers.clock().Before(a.expires))
	switch {
	case !expired:
		return nil
	case a.resumed:
		h.forgetStanding(ctx, conversation)
		return refused(reasonNoStanding)
	}
	err := h.mayUseCrewNamed(ctx, a.crew, identity.Caller{Identity: &a.id})
	switch {
	case err == nil:
		return nil
	case errors.Is(err, identity.ErrForbidden):
		h.forgetStanding(ctx, conversation)
		return refused(reasonRevoked)
	}
	handlerLog.Error(err, "Could not check the person's access again", "crew", a.crew)
	return refused(reasonCheck)
}

// loadStanding reads the conversation's records and keeps their asker in memory. A record of another person than the
// owner is removed.
func (h *Handler) loadStanding(ctx context.Context, owner, conversation string) (asker, *peerRefusal) {
	store, err := h.standings(ctx)
	var recs []standingRecord
	if err == nil {
		recs, err = store.Of(ctx, conversation)
	}
	if err != nil {
		handlerLog.Error(err, fmt.Sprintf(logStanding, "read"))
		return asker{}, refused(reasonCheck)
	}
	found := false
	for _, rec := range recs {
		if rec.PrincipalID != owner {
			h.removeRecord(ctx, store, rec.Conversation, rec.Crew)
			continue
		}
		h.peers.askers.keepResumed(conversation, rec.asker())
		found = true
	}
	if !found {
		return asker{}, refused(reasonNoStanding)
	}
	a, _ := h.peers.askers.get(conversation)
	return a, nil
}
