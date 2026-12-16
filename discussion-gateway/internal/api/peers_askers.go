package api

import (
	"net/http"
	"sync"

	"github.com/kubemoot/kubemoot/operator/pkg/identity"
)

// maxAskers bounds how many conversations' askers the door keeps standing for. When a new conversation needs
// room the oldest is dropped: a bound on memory, never a time. A conversation dropped this way, like every
// conversation after a restart, has no standing, and a peer call into it is refused until its person asks again.
const maxAskers = 4096

// asker is what the door keeps of a conversation's person: who they were when they last asked, and whether
// the conversation is incognito. The credential they were verified with is never kept.
type asker struct {
	id        identity.Identity
	incognito bool
}

// askerBook keeps, for each conversation, its asker, so a call another crew makes for the person is checked
// against the same rules as their own ask. It is memory only and holds no token: a door that restarted has no
// standing for a conversation and refuses the call, which fails closed.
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
func (b *askerBook) remember(conversation string, id *identity.Identity, incognito bool) {
	var held identity.Identity
	if id != nil {
		held = *id
		held.Credential = identity.Credential{}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.byID[conversation]; !ok {
		b.order = append(b.order, conversation)
		for len(b.order) > b.max {
			delete(b.byID, b.order[0])
			b.order = b.order[1:]
		}
	}
	b.byID[conversation] = asker{id: held, incognito: incognito}
}

// get is the asker kept for the conversation.
func (b *askerBook) get(conversation string) (asker, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	a, ok := b.byID[conversation]
	return a, ok
}

// rememberAsker is called when a person's question is queued.
func (h *Handler) rememberAsker(r *http.Request, conversationID string, incognito bool) {
	if h.peers == nil {
		return
	}
	h.peers.askers.remember(conversationID, callerOf(r).Identity, incognito)
}
