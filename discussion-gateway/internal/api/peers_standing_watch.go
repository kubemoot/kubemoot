package api

import (
	"context"
	"fmt"
	"sync"

	"github.com/nats-io/nats.go/jetstream"

	"github.com/kubemoot/kubemoot/discussion-gateway/internal/crewscope"
)

// A crew's standing of a conversation ends when the threads the crew held of it have all closed. One consumer of
// the crew's discussion stream serves every conversation of that crew with a standing (crewFollow), and each
// conversation has a standingWatch that counts its threads. Every transition is a message of the stream: a
// thread_start joins a thread, a thread_close ends one, and nothing waits for a time to pass.
//
// Lock order: Handler.peers.watchMu before a standingWatch's mu. Everything that begins or ends a standing, the
// store write included, happens under watchMu, so an end never deletes the record of a question admitted after it
// was decided.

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
	// pending counts the questions admitted or queued whose thread has not started: the standing is not over while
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

// admitStanding keeps the asker of a question the door admitted: the record is written, the asker remembered and the
// crew's threads of the conversation followed, under one lock. A standing that cannot be kept leaves nothing behind.
func (h *Handler) admitStanding(ctx context.Context, scope crewscope.Scope, conversation string, a asker) error {
	p := h.peers
	p.watchMu.Lock()
	defer p.watchMu.Unlock()
	store, err := h.standings(ctx)
	if err == nil {
		err = store.Put(ctx, recordOf(conversation, a))
	}
	if err != nil {
		p.askers.forget(conversation)
		return fmt.Errorf("writing the standing: %w", err)
	}
	p.askers.remember(conversation, a)
	if err := h.watchLocked(ctx, scope, conversation, 1); err != nil {
		h.removeRecord(ctx, store, conversation, scope.Crew)
		p.askers.forget(conversation)
		return err
	}
	return nil
}

// watchLocked follows the crew's threads of the conversation with pending questions on their way. A watch that exists
// gains them. Called with watchMu held.
func (h *Handler) watchLocked(ctx context.Context, scope crewscope.Scope, conversation string, pending int) error {
	p := h.peers
	cf := p.follows[scope.Crew]
	if cf == nil {
		js, err := h.natsClient.JetStream()
		if err != nil {
			return err
		}
		if cf, err = h.followCrew(ctx, js, scope); err != nil {
			return err
		}
		p.follows[scope.Crew] = cf
	}
	if w, ok := cf.watches[conversation]; ok {
		w.expect(pending)
		return nil
	}
	cf.watches[conversation] = &standingWatch{h: h, scope: scope, conversation: conversation, armed: pending > 0,
		pending: pending, threads: map[string]bool{}, closedSeen: map[string]bool{}}
	return nil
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
		if w := h.routeThread(crew, m); w != nil {
			w.onMessage(ctx, m)
		} else if m.data.MessageType == msgThreadClose {
			h.noteEarlyClose(crew, m.data.ThreadID)
		}
	}
}

// routeThread is the watch a thread message belongs to: a thread_start of a watched conversation joins the watch, and
// a thread_close goes to the watch its thread joined.
func (h *Handler) routeThread(crew string, m discussMsg) *standingWatch {
	p := h.peers
	p.watchMu.Lock()
	defer p.watchMu.Unlock()
	cf := p.follows[crew]
	if cf == nil {
		return nil
	}
	if m.data.MessageType == msgThreadClose {
		return cf.byThread[m.data.ThreadID]
	}
	w := cf.watches[conversationOf(m.data)]
	if w != nil {
		cf.byThread[m.data.ThreadID] = w
	}
	return w
}

// noteEarlyClose tells the watches of a crew that a thread closed, for those a restarted door is still arming.
func (h *Handler) noteEarlyClose(crew, thread string) {
	p := h.peers
	p.watchMu.Lock()
	defer p.watchMu.Unlock()
	cf := p.follows[crew]
	if cf == nil {
		return
	}
	for _, w := range cf.watches {
		w.mu.Lock()
		if !w.armed {
			w.closedSeen[thread] = true
		}
		w.mu.Unlock()
	}
}

// expect counts more questions on their way to a thread.
func (w *standingWatch) expect(pending int) {
	w.mu.Lock()
	w.pending += pending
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

// end ends the crew's standing of the conversation, unless a question admitted since the end was decided has made it
// live again: the watch is dropped, the crew's consumer with it when it was the last, and the crew's record is deleted,
// the asker too when no other crew holds the conversation.
func (w *standingWatch) end(ctx context.Context) {
	p := w.h.peers
	p.watchMu.Lock()
	cf := p.follows[w.scope.Crew]
	if cf == nil || cf.watches[w.conversation] != w {
		p.watchMu.Unlock()
		return
	}
	w.mu.Lock()
	still := w.overLocked()
	w.mu.Unlock()
	if !still {
		p.watchMu.Unlock()
		return
	}
	stop := p.dropWatchLocked(w)
	w.h.deleteCrewStanding(context.WithoutCancel(ctx), w)
	p.watchMu.Unlock()
	if stop != nil {
		stop()
	}
}

// dropWatchLocked removes the watch, and the crew's consumer when no watch is left, and returns the function that
// stops that consumer. Called with watchMu held.
func (p *peerSupport) dropWatchLocked(w *standingWatch) func() {
	cf := p.follows[w.scope.Crew]
	delete(cf.watches, w.conversation)
	for thread, owner := range cf.byThread {
		if owner == w {
			delete(cf.byThread, thread)
		}
	}
	if len(cf.watches) > 0 {
		return nil
	}
	delete(p.follows, w.scope.Crew)
	return cf.stop
}

// deleteCrewStanding deletes the crew's record of the watch's conversation, and the asker when no other crew's watch
// holds the conversation. Called with watchMu held.
func (h *Handler) deleteCrewStanding(ctx context.Context, w *standingWatch) {
	p := h.peers
	store, err := h.standings(ctx)
	if err == nil {
		h.removeRecord(ctx, store, w.conversation, w.scope.Crew)
	} else {
		handlerLog.Error(err, fmt.Sprintf(logStanding, "remove"))
	}
	for _, other := range p.follows {
		if _, held := other.watches[w.conversation]; held {
			return
		}
	}
	p.askers.forget(w.conversation)
}

// forgetStanding ends the conversation's standing everywhere: its watches, its asker and its records. The door does
// this when a conversation is erased, when a person's access ended, and when a record cannot be trusted.
func (h *Handler) forgetStanding(ctx context.Context, conversation string) {
	p := h.peers
	if p == nil {
		return
	}
	p.watchMu.Lock()
	var stops []func()
	for _, cf := range p.follows {
		if w, ok := cf.watches[conversation]; ok {
			if stop := p.dropWatchLocked(w); stop != nil {
				stops = append(stops, stop)
			}
		}
	}
	p.askers.forget(conversation)
	store, err := h.standings(ctx)
	if err == nil {
		err = store.DeleteOf(ctx, conversation)
	}
	p.watchMu.Unlock()
	if err != nil {
		handlerLog.Error(err, fmt.Sprintf(logStanding, "remove"))
	}
	for _, stop := range stops {
		stop()
	}
}

// ResumeStandings takes up again the standing records a restarted door finds. A record whose crew holds no open thread
// of the conversation and no queued question of it is ignored and removed; any other is followed again until the
// threads close. It returns how many it kept. A record that cannot be checked is left for the next restart.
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
		if h.resumeStanding(ctx, js, store, rec) {
			kept++
		}
	}
	return kept, nil
}

// resumeStanding keeps one record when its crew has an open thread of the conversation or a question of it queued, and
// removes it otherwise.
func (h *Handler) resumeStanding(
	ctx context.Context, js jetstream.JetStream, store standingStore, rec standingRecord,
) bool {
	scope, err := crewscope.New(h.namespace, rec.Crew)
	if err != nil {
		h.removeRecord(ctx, store, rec.Conversation, rec.Crew)
		return false
	}
	queued, threads, err := h.heldBy(ctx, js, scope, rec.Conversation)
	if err != nil {
		handlerLog.Error(err, "Could not read what a crew holds of a conversation with a standing", "crew", rec.Crew)
		return false
	}
	if queued == 0 && !anyOpen(threads) {
		h.removeRecord(ctx, store, rec.Conversation, rec.Crew)
		return false
	}
	return h.armResumed(ctx, scope, rec, queued, threads)
}

// heldBy is how many of the conversation's questions the crew has queued and the threads it holds of it.
func (h *Handler) heldBy(
	ctx context.Context, js jetstream.JetStream, scope crewscope.Scope, conversation string,
) (int, []conversationThread, error) {
	threads, err := threadsOfConversation(ctx, js, scope, conversation)
	if err != nil {
		return 0, nil, err
	}
	queue, err := readRequestQueue(ctx, js, scope)
	if err != nil {
		return 0, nil, err
	}
	queued := 0
	for _, q := range queue {
		if q.req.ConversationID == conversation && (!q.taken || !begun(q, threads, nil)) {
			queued++
		}
	}
	return queued, threads, nil
}

// anyOpen is whether one of the threads is open.
func anyOpen(threads []conversationThread) bool {
	for _, t := range threads {
		if t.open() {
			return true
		}
	}
	return false
}

// armResumed follows the record's threads again and gives the watch what was read, so it decides from that and from
// what follows. The asker is the record's, unless a question has made a live one since the restart.
func (h *Handler) armResumed(
	ctx context.Context, scope crewscope.Scope, rec standingRecord, queued int, threads []conversationThread,
) bool {
	p := h.peers
	p.watchMu.Lock()
	if err := h.watchLocked(ctx, scope, rec.Conversation, 0); err != nil {
		p.watchMu.Unlock()
		handlerLog.Error(err, "Could not follow the threads of a conversation", "crew", scope.Crew)
		return false
	}
	p.askers.keepResumed(rec.Conversation, rec.asker())
	w := p.follows[scope.Crew].watches[rec.Conversation]
	p.watchMu.Unlock()
	w.mu.Lock()
	w.pending += queued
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
	return true
}

// removeRecord deletes a crew's record of a conversation and logs a delete that failed.
func (h *Handler) removeRecord(ctx context.Context, store standingStore, conversation, crew string) {
	if err := store.Delete(ctx, conversation, crew); err != nil {
		handlerLog.Error(err, fmt.Sprintf(logStanding, "remove"), "crew", crew)
	}
}
