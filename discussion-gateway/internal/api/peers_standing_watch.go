package api

import (
	"context"
	"sync"

	"github.com/nats-io/nats.go/jetstream"

	"github.com/kubemoot/kubemoot/discussion-gateway/internal/crewscope"
)

// A conversation's standing ends when the threads its crew held of it have all closed. One consumer of the crew's
// discussion stream serves every conversation of that crew with a standing (crewFollow), and each conversation
// has a standingWatch that counts its threads. Every transition is a message of the stream: a thread_start joins a
// thread, a thread_close ends one, and nothing waits for a time to pass.

// crewFollow is the one consumer of a crew's discussion stream, and the watches it feeds.
type crewFollow struct {
	stop     func()
	watches  map[string]*standingWatch // by conversation
	byThread map[string]*standingWatch // by thread, once the thread began
}

// standingWatch counts the threads of one conversation of one crew.
type standingWatch struct {
	h            *Handler
	scope        crewscope.Scope
	conversation string

	mu sync.Mutex
	// pending counts the questions the door admitted whose thread has not started: the standing is not over while
	// one is on its way.
	pending int
	// threads maps each thread of the conversation seen to whether it has closed.
	threads map[string]bool
	// closedSeen holds the threads that closed while a restarted door was still reading, so a close that came
	// between the read and the consumer is not lost.
	closedSeen map[string]bool
	// armed is false while a restarted door reads the threads that were open, so nothing is decided on half of them.
	armed bool
}

// watchStanding follows the crew's threads of the conversation. A question admitted while the conversation is
// already followed adds one thread to wait for: fresh says the call comes from a question being admitted.
func (h *Handler) watchStanding(ctx context.Context, scope crewscope.Scope, conversation string, fresh bool) {
	p := h.peers
	p.watchMu.Lock()
	defer p.watchMu.Unlock()
	cf := p.follows[scope.Crew]
	if cf == nil {
		js, err := h.natsClient.JetStream()
		if err != nil {
			handlerLog.Error(err, "Could not follow the threads of a conversation", "crew", scope.Crew)
			return
		}
		if cf, err = h.followCrew(ctx, js, scope); err != nil {
			handlerLog.Error(err, "Could not follow the threads of a conversation", "crew", scope.Crew)
			return
		}
		p.follows[scope.Crew] = cf
	}
	if w, ok := cf.watches[conversation]; ok {
		if fresh {
			w.expect()
		}
		return
	}
	w := &standingWatch{h: h, scope: scope, conversation: conversation, armed: fresh,
		threads: map[string]bool{}, closedSeen: map[string]bool{}}
	if fresh {
		w.pending = 1
	}
	cf.watches[conversation] = w
}

// followCrew starts the consumer of the crew's discussion stream, from now on. It lives as long as a watch needs it
// and ends with the door.
func (h *Handler) followCrew(ctx context.Context, js jetstream.JetStream, scope crewscope.Scope) (*crewFollow, error) {
	cf := &crewFollow{watches: map[string]*standingWatch{}, byThread: map[string]*standingWatch{}}
	run, cancel := context.WithCancel(context.WithoutCancel(ctx))
	stopOnShutdown := context.AfterFunc(h.streamsEnd, cancel)
	feed := peerFollower{scope: scope, filter: scope.DiscussFilter(), on: h.standingMessage(scope.Crew)}
	stop, err := feed.start(run, js, false)
	if err != nil {
		cancel()
		stopOnShutdown()
		return nil, err
	}
	cf.stop = func() {
		stop()
		cancel()
		stopOnShutdown()
	}
	return cf, nil
}

// standingMessage is the handler of a crew's consumer: it hands each thread_start and thread_close to the watch of
// the conversation the thread belongs to.
func (h *Handler) standingMessage(crew string) func(context.Context, discussMsg) {
	return func(ctx context.Context, m discussMsg) {
		if m.data.MessageType != msgThreadStart && m.data.MessageType != msgThreadClose {
			return
		}
		p := h.peers
		p.watchMu.Lock()
		cf := p.follows[crew]
		var w *standingWatch
		if cf != nil && m.data.MessageType == msgThreadStart {
			if w = cf.watches[conversationOf(m.data)]; w != nil {
				cf.byThread[m.data.ThreadID] = w
			}
		} else if cf != nil {
			w = cf.byThread[m.data.ThreadID]
		}
		p.watchMu.Unlock()
		if w == nil && m.data.MessageType == msgThreadClose {
			h.noteEarlyClose(m.data.ThreadID, crew)
			return
		}
		if w != nil {
			w.onMessage(ctx, m)
		}
	}
}

// noteEarlyClose tells the watches of a crew that a thread closed, for those still being armed.
func (h *Handler) noteEarlyClose(thread, crew string) {
	p := h.peers
	p.watchMu.Lock()
	var unarmed []*standingWatch
	if cf := p.follows[crew]; cf != nil {
		for _, w := range cf.watches {
			unarmed = append(unarmed, w)
		}
	}
	p.watchMu.Unlock()
	for _, w := range unarmed {
		w.mu.Lock()
		if !w.armed {
			w.closedSeen[thread] = true
		}
		w.mu.Unlock()
	}
}

// expect counts one more question on its way to a thread.
func (w *standingWatch) expect() {
	w.mu.Lock()
	w.pending++
	w.mu.Unlock()
}

// onMessage takes a thread_start or thread_close of the watch's conversation.
func (w *standingWatch) onMessage(ctx context.Context, m discussMsg) {
	w.mu.Lock()
	if m.data.MessageType == msgThreadStart {
		w.joinLocked(m.data.ThreadID)
	} else if _, known := w.threads[m.data.ThreadID]; known {
		w.threads[m.data.ThreadID] = true
	}
	over := w.overLocked()
	w.mu.Unlock()
	if over {
		w.end(ctx)
	}
}

// joinLocked counts a thread of this conversation that began.
func (w *standingWatch) joinLocked(thread string) {
	if _, known := w.threads[thread]; !known {
		w.threads[thread] = false
		if w.pending > 0 {
			w.pending--
		}
	}
}

// overLocked is whether the conversation has had threads, none is open and none is on its way.
func (w *standingWatch) overLocked() bool {
	if !w.armed || w.pending > 0 || len(w.threads) == 0 {
		return false
	}
	for _, closed := range w.threads {
		if !closed {
			return false
		}
	}
	return true
}

// end ends the standing: the watch is dropped, the crew's consumer too when it was the last, and the record is
// deleted unless another crew's thread of the conversation is still followed.
func (w *standingWatch) end(ctx context.Context) {
	p := w.h.peers
	p.watchMu.Lock()
	cf := p.follows[w.scope.Crew]
	if cf == nil || cf.watches[w.conversation] != w {
		p.watchMu.Unlock()
		return
	}
	delete(cf.watches, w.conversation)
	for thread, owner := range cf.byThread {
		if owner == w {
			delete(cf.byThread, thread)
		}
	}
	if len(cf.watches) == 0 {
		delete(p.follows, w.scope.Crew)
		defer func() { go cf.stop() }()
	}
	others := false
	for _, other := range p.follows {
		_, held := other.watches[w.conversation]
		others = others || held
	}
	p.watchMu.Unlock()
	if !others {
		w.h.dropStanding(context.WithoutCancel(ctx), w.conversation)
	}
}

// ResumeStandings takes up again the standing records a restarted door finds. A record whose conversation has no open
// thread of its crew is ignored and removed; any other is followed again until its threads close. It returns how many
// it kept. A record that cannot be checked is left for the next restart.
func (h *Handler) ResumeStandings(ctx context.Context) (int, error) {
	if h.peers == nil || !h.natsClient.IsConfigured() {
		return 0, nil
	}
	js, err := h.natsClient.JetStream()
	if err != nil {
		return 0, err
	}
	store, err := h.standings(ctx)
	if err != nil {
		return 0, err
	}
	records, err := store.All(ctx)
	if err != nil {
		return 0, err
	}
	kept := 0
	for _, rec := range records {
		if h.resumeStanding(ctx, js, rec) {
			kept++
		}
	}
	return kept, nil
}

// resumeStanding keeps one record when its conversation has an open thread, and removes it otherwise.
func (h *Handler) resumeStanding(ctx context.Context, js jetstream.JetStream, rec standingRecord) bool {
	scope, err := crewscope.New(h.namespace, rec.Crew)
	if err != nil {
		h.dropStanding(ctx, rec.Conversation)
		return false
	}
	h.watchStanding(ctx, scope, rec.Conversation, false)
	threads, err := threadsOfConversation(ctx, js, scope, rec.Conversation)
	if err != nil {
		handlerLog.Error(err, "Could not read the threads of a conversation with a standing", "crew", rec.Crew)
		return false
	}
	open := false
	for _, t := range threads {
		open = open || t.open()
	}
	if !open {
		h.endResumed(ctx, scope, rec.Conversation)
		return false
	}
	h.peers.askers.remember(rec.Conversation, rec.asker())
	h.arm(ctx, scope, rec.Conversation, threads)
	return true
}

// endResumed ends the watch made for a record that turned out to have no open thread.
func (h *Handler) endResumed(ctx context.Context, scope crewscope.Scope, conversation string) {
	if w := h.watchOf(scope.Crew, conversation); w != nil {
		w.end(ctx)
		return
	}
	h.dropStanding(ctx, conversation)
}

// arm gives a resumed watch the threads that were read and lets it decide from them and from what follows.
func (h *Handler) arm(ctx context.Context, scope crewscope.Scope, conversation string, threads []conversationThread) {
	w := h.watchOf(scope.Crew, conversation)
	if w == nil {
		return
	}
	w.mu.Lock()
	for _, t := range threads {
		if closed, seen := w.threads[t.id]; !seen || !closed {
			w.threads[t.id] = t.closed || w.closedSeen[t.id]
		}
	}
	w.armed = true
	over := w.overLocked()
	w.mu.Unlock()
	if over {
		w.end(ctx)
	}
}

// watchOf is the watch of the crew's threads of the conversation, nil when there is none.
func (h *Handler) watchOf(crew, conversation string) *standingWatch {
	p := h.peers
	p.watchMu.Lock()
	defer p.watchMu.Unlock()
	if cf := p.follows[crew]; cf != nil {
		return cf.watches[conversation]
	}
	return nil
}
