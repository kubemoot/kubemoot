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
)

// peerEffects is what the state of a call needs done in the world: the door's three acts.
type peerEffects interface {
	// save writes the call's lineage record.
	save(ctx context.Context, rec lineage.Record) error
	// stopCallee asks the callee's thread to stop.
	stopCallee(ctx context.Context, rec lineage.Record) error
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
	synthesis     string
	hasSynthesis  bool
	stopped       bool
	calleeClosed  bool
	callerClosed  bool
	stopRequested bool
	done          chan struct{}
	finished      bool
}

func newPeerCall(rec lineage.Record, fx peerEffects) *peerCall {
	return &peerCall{rec: rec, fx: fx, done: make(chan struct{}), finished: rec.Done()}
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

// onCaller takes a message of the caller's thread. Its close ends the call: the callee is stopped, the
// call is recorded canceled, and no answer is delivered to a thread that is closed.
func (c *peerCall) onCaller(ctx context.Context, m discussMsg) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.finished || m.data.ThreadID != c.rec.CallerThread || m.data.MessageType != msgThreadClose || c.callerClosed {
		return
	}
	c.callerClosed = true
	c.rec.Outcome = lineage.OutcomeCanceled
	c.saveLocked(ctx)
	if c.rec.CalleeThread != "" && !c.calleeClosed {
		c.stopLocked(ctx)
	}
}

// settle is the callee's thread closing: the call ends with the answer it has, or without one.
func (c *peerCall) settle(ctx context.Context) {
	if c.callerClosed {
		c.finishIf(true)
		return
	}
	outcome, content := lineage.OutcomeSettled, c.synthesis
	switch {
	case c.stopped:
		outcome, content = lineage.OutcomeCanceled, "The crew's thread was stopped before it answered."
	case !c.hasSynthesis:
		outcome, content = lineage.OutcomeFailed, "The crew's thread ended without an answer."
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
