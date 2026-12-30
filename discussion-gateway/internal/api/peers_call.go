package api

import (
	"context"
	"sync"

	"github.com/kubemoot/kubemoot/operator/pkg/lineage"
)

// A peer call lives exactly as long as the caller's thread. The door follows two threads for each call:
// the callee's, to join it to its lineage record by requestId and to carry its answer to the caller,
// and the caller's, to stop the callee when the caller's thread closes. Every transition is a message
// on one of the two threads: nothing here waits for a time to pass.

// Metadata keys of a thread_start and a peer_answer.
const (
	metaRequestID    = "requestId"
	metaPeerCrew     = "peerCrew"
	metaPeerThreadID = "peerThreadId"
	metaPeerOutcome  = "peerOutcome"
	// msgPeerAnswer is the message the door puts into the caller's thread.
	msgPeerAnswer = "peer_answer"
	// outcomeCalling is the outcome of the peer_answer the door sends when it admits a call: the call began and has
	// no end yet. The caller's coordinator holds its thread open until the call's outcome arrives.
	outcomeCalling = "calling"
	// contentCalling and contentNotQueued are the content of the peer_answer of a call that began, and of one whose
	// question could not be queued.
	contentCalling    = "The call to the other crew is made. Its answer, or why there is none, follows."
	contentNotQueued  = "The call to the other crew could not be made."
	contentUnanswered = "The crew's thread ended without an answer."
)

// peerEffects is what the state of a call needs done in the world: the door's three acts.
type peerEffects interface {
	// save writes the call's lineage record.
	save(ctx context.Context, rec lineage.Record) error
	// stopCallee asks the callee's thread to stop.
	stopCallee(ctx context.Context, rec lineage.Record) error
	// dropQueued removes the call's question from the callee's request queue and says whether it is gone before the
	// callee's coordinator took it, so the callee never starts it.
	dropQueued(ctx context.Context, rec lineage.Record) (bool, error)
	// answerCaller puts a peer_answer into the caller's thread.
	answerCaller(ctx context.Context, rec lineage.Record, outcome, content string) error
}

// peerCall is the state of one admitted call, driven by the messages of the two threads. The zero value
// is not usable: build it with newPeerCall.
type peerCall struct {
	mu  sync.Mutex
	rec lineage.Record
	fx  peerEffects
	// synthesis is the callee's answer once it has one, and stopped says the callee's thread ended on a stop.
	synthesis    string
	hasSynthesis bool
	// unanswered says the callee closed its turn as not answered: its synthesis says why.
	unanswered    bool
	stopped       bool
	calleeClosed  bool
	callerClosed  bool
	stopRequested bool
	done          chan struct{}
	finished      bool
}

func newPeerCall(rec lineage.Record, fx peerEffects) *peerCall {
	c := &peerCall{rec: rec, fx: fx, done: make(chan struct{}), finished: rec.Done(), callerClosed: rec.StopRequested}
	if c.finished {
		close(c.done)
	}
	return c
}

// resume takes up a call a restarted door read from its record: a call whose stop was requested goes on from
// there, and the callee is asked again to stop, since the first ask may never have been sent. A stop requested
// before the callee's thread was known has nothing to wait for and ends canceled.
func (c *peerCall) resume(ctx context.Context) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.finished || !c.rec.StopRequested {
		return
	}
	if c.rec.CalleeThread == "" {
		c.endUnstartedLocked(ctx)
		return
	}
	c.stopLocked(ctx)
}

// endUnstartedLocked ends a call whose caller closed before the callee's thread began: the question is taken out of
// the callee's queue, and when it is gone the call is canceled at once, with nothing to wait for. A question the
// callee's coordinator already took is not canceled here: its thread will begin, and the join stops it.
func (c *peerCall) endUnstartedLocked(ctx context.Context) {
	removed, err := c.fx.dropQueued(ctx, c.rec)
	if err != nil {
		handlerLog.Error(err, "Could not remove the queued question of a canceled peer call", "callee", c.rec.CalleeCrew)
	}
	if removed {
		c.cancelLocked(ctx)
		return
	}
	c.saveLocked(ctx)
}

// cancelLocked ends the call canceled, with no answer: its caller's thread is closed.
func (c *peerCall) cancelLocked(ctx context.Context) {
	c.rec.Outcome = lineage.OutcomeCanceled
	c.saveLocked(ctx)
	c.finishIf(true)
}

// Done is closed when the call needs nothing more from the door.
func (c *peerCall) Done() <-chan struct{} { return c.done }

// onCallee takes a message of the callee crew's discussion stream.
func (c *peerCall) onCallee(ctx context.Context, m discussMsg) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.finished {
		return
	}
	if c.rec.CalleeThread == "" {
		c.join(ctx, m)
		return
	}
	if m.data.ThreadID != c.rec.CalleeThread {
		return
	}
	switch m.data.MessageType {
	case msgSynthesis:
		c.synthesis, c.hasSynthesis = m.data.Content, true
		c.stopped = metaString(m.data, metaOutcome) == outcomeStopped
		c.unanswered = metaString(m.data, metaOutcome) == outcomeNoAnswer
	case msgThreadClose:
		c.calleeClosed = true
		c.settle(ctx)
	}
}

// join ties the callee's thread to the record: the thread_start that carries this call's requestId.
// When the caller's thread closed before the callee's began, the callee is stopped at once.
func (c *peerCall) join(ctx context.Context, m discussMsg) {
	if m.data.MessageType != msgThreadStart || metaString(m.data, metaRequestID) != c.rec.RequestID {
		return
	}
	c.rec.CalleeThread, c.rec.CalleeChannel = m.data.ThreadID, channelOf(m.data)
	c.saveLocked(ctx)
	if c.callerClosed {
		c.stopLocked(ctx)
	}
}

// onCaller takes a message of the caller's thread. Its close ends the call. The stop is recorded first, so
// a restarted door still knows the callee must stop, and the callee is asked to stop. The call is canceled
// when the callee's thread has closed, and no answer is delivered to a thread that is closed. A call
// whose callee never started a thread has its question taken out of the callee's queue and is canceled at once.
func (c *peerCall) onCaller(ctx context.Context, m discussMsg) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.finished || m.data.ThreadID != c.rec.CallerThread || m.data.MessageType != msgThreadClose || c.callerClosed {
		return
	}
	c.callerClosed = true
	c.rec.StopRequested = true
	if c.rec.CalleeThread == "" {
		c.endUnstartedLocked(ctx)
		return
	}
	c.saveLocked(ctx)
	if !c.calleeClosed {
		c.stopLocked(ctx)
	}
}

// onCalleeUnavailable ends a call whose callee has not begun a thread: the crew stopped being served or ready, so
// no thread will come, and the caller's thread, which is held while the call has no outcome, reads why. A call
// whose callee began, or whose caller closed, is not this call's to end.
func (c *peerCall) onCalleeUnavailable(ctx context.Context, reason string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.finished || c.rec.CalleeThread != "" || c.callerClosed {
		return
	}
	c.rec.Outcome = lineage.OutcomeUnavailable
	c.saveLocked(ctx)
	if err := c.fx.answerCaller(ctx, c.rec, lineage.OutcomeUnavailable, reason); err != nil {
		handlerLog.Error(err, "Could not put a peer answer into the caller's thread", "callee", c.rec.CalleeCrew)
	}
	c.finishIf(true)
}

// settle is the callee's thread closing: the call ends with the answer it has, or without one.
func (c *peerCall) settle(ctx context.Context) {
	if c.callerClosed {
		c.cancelLocked(ctx)
		return
	}
	outcome, content := lineage.OutcomeSettled, c.synthesis
	switch {
	case c.stopped:
		outcome, content = lineage.OutcomeCanceled, "The crew's thread was stopped before it answered."
	case !c.hasSynthesis:
		outcome, content = lineage.OutcomeFailed, contentUnanswered
	case c.unanswered:
		outcome, content = lineage.OutcomeFailed, contentUnanswered+" It said:\n\n"+c.synthesis
	}
	c.rec.Outcome = outcome
	c.saveLocked(ctx)
	if err := c.fx.answerCaller(ctx, c.rec, outcome, content); err != nil {
		handlerLog.Error(err, "Could not put a peer answer into the caller's thread", "callee", c.rec.CalleeCrew)
	}
	c.finishIf(true)
}

func (c *peerCall) stopLocked(ctx context.Context) {
	if c.stopRequested {
		return
	}
	c.stopRequested = true
	if err := c.fx.stopCallee(ctx, c.rec); err != nil {
		handlerLog.Error(err, "Could not stop the thread of a canceled peer call", "callee", c.rec.CalleeCrew)
	}
}

func (c *peerCall) saveLocked(ctx context.Context) {
	if err := c.fx.save(ctx, c.rec); err != nil {
		handlerLog.Error(err, "Could not write a lineage record", "callee", c.rec.CalleeCrew)
	}
}

func (c *peerCall) finishIf(ok bool) {
	if ok && !c.finished {
		c.finished = true
		close(c.done)
	}
}
