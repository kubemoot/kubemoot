package api

import (
	"context"
	"sync"
	"testing"

	"github.com/kubemoot/kubemoot/operator/pkg/bus"
	"github.com/kubemoot/kubemoot/operator/pkg/lineage"
)

// fakeWorld records what the state of a call asked the door to do.
type fakeWorld struct {
	mu       sync.Mutex
	saved    []lineage.Record
	stopped  []string
	answered []answered
	// taken says the callee's coordinator already took the call's question, so it cannot be removed; dropped
	// counts the removals asked for.
	taken   bool
	dropped int
}

type answered struct{ outcome, content string }

func (f *fakeWorld) save(_ context.Context, rec lineage.Record) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.saved = append(f.saved, rec)
	return nil
}

func (f *fakeWorld) stopCallee(_ context.Context, rec lineage.Record) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stopped = append(f.stopped, rec.CalleeThread)
	return nil
}

func (f *fakeWorld) dropQueued(context.Context, lineage.Record) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.dropped++
	return !f.taken, nil
}

func (f *fakeWorld) answerCaller(_ context.Context, _ lineage.Record, outcome, content string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.answered = append(f.answered, answered{outcome, content})
	return nil
}

func (f *fakeWorld) last() lineage.Record { return f.saved[len(f.saved)-1] }

const (
	callReq    = "req-1"
	callerThr  = "caller-t"
	calleeThr  = "callee-t"
	otherThr   = "other-t"
	callAnswer = "the nodes are fine"
)

func newCall() (*peerCall, *fakeWorld) {
	w := &fakeWorld{}
	rec := lineage.Record{RequestID: callReq, Conversation: "c1", CallerCrew: "a", CallerThread: callerThr,
		CallerChannel: "broadcast", CalleeCrew: "b", Chain: []lineage.Hop{{Crew: "a"}, {Crew: "b"}}, Depth: 1}
	return newPeerCall(rec, w), w
}

func msg(thread, typ string, meta map[string]interface{}, content string) discussMsg {
	return discussMsg{data: bus.DiscussionMessage{ThreadID: thread, MessageType: bus.DiscussionMessageMessageType(typ),
		Content: content, Channel: "broadcast", Metadata: meta}}
}

func calleeStart(thread, requestID string) discussMsg {
	return msg(thread, msgThreadStart, map[string]interface{}{metaRequestID: requestID, metaConversationID: "c1"}, "q")
}

func isDone(c *peerCall) bool {
	select {
	case <-c.Done():
		return true
	default:
		return false
	}
}

// The callee's thread is the one whose thread_start carries this call's requestId; no other joins.
func TestACallJoinsOnlyTheThreadThatCarriesItsRequestID(t *testing.T) {
	ctx := context.Background()
	for name, m := range map[string]discussMsg{
		"another call's thread":     calleeStart(otherThr, "req-2"),
		"a person's thread":         msg(otherThr, msgThreadStart, map[string]interface{}{metaConversationID: "c1"}, "q"),
		"a message that is not one": msg(calleeThr, msgSynthesis, map[string]interface{}{metaRequestID: callReq}, "x"),
	} {
		c, w := newCall()
		c.onCallee(ctx, m)
		if len(w.saved) != 0 || c.rec.CalleeThread != "" {
			t.Errorf("%s joined the call: %+v", name, c.rec)
		}
	}
	c, w := newCall()
	c.onCallee(ctx, calleeStart(calleeThr, callReq))
	if got := w.last(); got.CalleeThread != calleeThr || got.CalleeChannel != "broadcast" {
		t.Fatalf("the callee's thread is not joined: %+v", got)
	}
}

func TestASettledCalleeAnswersTheCaller(t *testing.T) {
	ctx := context.Background()
	c, w := newCall()
	c.onCallee(ctx, calleeStart(calleeThr, callReq))
	c.onCallee(ctx, msg(otherThr, msgSynthesis, nil, "not ours"))
	c.onCallee(ctx, msg(calleeThr, msgSynthesis, nil, callAnswer))
	if isDone(c) || len(w.answered) != 0 {
		t.Fatal("the call ended before the callee's thread closed")
	}
	c.onCallee(ctx, msg(calleeThr, msgThreadClose, nil, ""))
	if len(w.answered) != 1 || w.answered[0] != (answered{lineage.OutcomeSettled, callAnswer}) {
		t.Fatalf("answers %+v", w.answered)
	}
	if w.last().Outcome != lineage.OutcomeSettled || !isDone(c) {
		t.Fatalf("the record does not say settled: %+v", w.last())
	}
}

func TestACalleeThatClosesWithoutAnAnswerFailed(t *testing.T) {
	ctx := context.Background()
	c, w := newCall()
	c.onCallee(ctx, calleeStart(calleeThr, callReq))
	c.onCallee(ctx, msg(calleeThr, msgThreadClose, nil, ""))
	if len(w.answered) != 1 || w.answered[0].outcome != lineage.OutcomeFailed || w.last().Outcome != lineage.OutcomeFailed {
		t.Fatalf("%+v %+v", w.answered, w.last())
	}
}

// A callee that closed its turn as not answered brought no answer: the call failed, and the caller reads why.
func TestACalleeThatClosesAsNotAnsweredFailed(t *testing.T) {
	ctx := context.Background()
	c, w := newCall()
	c.onCallee(ctx, calleeStart(calleeThr, callReq))
	c.onCallee(ctx, msg(calleeThr, msgSynthesis, map[string]interface{}{metaOutcome: outcomeNoAnswer}, "Nothing to say."))
	c.onCallee(ctx, msg(calleeThr, msgThreadClose, nil, ""))
	want := contentUnanswered + " It said:\n\nNothing to say."
	if len(w.answered) != 1 || w.answered[0] != (answered{lineage.OutcomeFailed, want}) {
		t.Fatalf("answers %+v", w.answered)
	}
}

// A callee thread a person stopped closes with the stopped text: that is a canceled call, not an answer.
func TestACalleeThreadThatWasStoppedIsACanceledCall(t *testing.T) {
	ctx := context.Background()
	c, w := newCall()
	c.onCallee(ctx, calleeStart(calleeThr, callReq))
	c.onCallee(ctx, msg(calleeThr, msgSynthesis, map[string]interface{}{metaOutcome: outcomeStopped}, "Stopped."))
	c.onCallee(ctx, msg(calleeThr, msgThreadClose, nil, ""))
	if len(w.answered) != 1 || w.answered[0].outcome != lineage.OutcomeCanceled {
		t.Fatalf("%+v", w.answered)
	}
}

// The caller's thread closing asks the callee to stop and records that; the call is canceled when the
// callee's thread has closed, and the callee's late answer is dropped, since nobody is there to read it.
func TestTheCallersCloseStopsTheCalleeAndDropsItsAnswer(t *testing.T) {
	ctx := context.Background()
	c, w := newCall()
	c.onCallee(ctx, calleeStart(calleeThr, callReq))
	c.onCaller(ctx, msg(callerThr, msgThreadClose, nil, ""))
	if len(w.stopped) != 1 || w.stopped[0] != calleeThr || !w.last().StopRequested || w.last().Outcome != "" || isDone(c) {
		t.Fatalf("stopped %v, record %+v", w.stopped, w.last())
	}
	c.onCallee(ctx, msg(calleeThr, msgSynthesis, nil, callAnswer))
	c.onCallee(ctx, msg(calleeThr, msgThreadClose, nil, ""))
	if len(w.answered) != 0 || !isDone(c) || w.last().Outcome != lineage.OutcomeCanceled {
		t.Fatalf("answers %+v, record %+v", w.answered, w.last())
	}
}

// Only the close of the caller's own thread stops the callee, and a second close does not stop it again.
func TestOnlyTheCallersOwnCloseStopsTheCalleeAndOnlyOnce(t *testing.T) {
	ctx := context.Background()
	c, w := newCall()
	c.onCallee(ctx, calleeStart(calleeThr, callReq))
	c.onCaller(ctx, msg(otherThr, msgThreadClose, nil, ""))
	c.onCaller(ctx, msg(callerThr, msgSynthesis, nil, "mid"))
	if len(w.stopped) != 0 {
		t.Fatal("a message that is not the caller's own close stopped the callee")
	}
	c.onCaller(ctx, msg(callerThr, msgThreadClose, nil, ""))
	c.onCaller(ctx, msg(callerThr, msgThreadClose, nil, ""))
	if len(w.stopped) != 1 {
		t.Fatalf("stopped %v", w.stopped)
	}
}

// A caller that closes before any callee thread began has nothing to wait for: the call is canceled at once
// and its followers end, so a callee that is down leaves nothing running in the door.
func TestACallerThatClosedBeforeTheCalleeBeganStopsItAtTheJoin(t *testing.T) {
	ctx := context.Background()
	c, w := newCall()
	c.onCaller(ctx, msg(callerThr, msgThreadClose, nil, ""))
	if len(w.stopped) != 0 || !isDone(c) || w.last().Outcome != lineage.OutcomeCanceled || len(w.answered) != 0 {
		t.Fatalf("stopped %v, record %+v", w.stopped, w.last())
	}
	c.onCallee(ctx, calleeStart(calleeThr, callReq))
	if len(w.saved) != 1 {
		t.Fatal("a callee thread that began after the cancel was joined")
	}
}

// A door that restarts after it asked the callee to stop, and before the callee closed, is not done with the
// call: the record says a stop was requested, so the callee is asked again and the call is canceled when its
// thread closes.
func TestARestartedDoorFinishesAStopItHadRequested(t *testing.T) {
	ctx := context.Background()
	rec := lineage.Record{RequestID: callReq, Conversation: "c1", CallerCrew: "a", CallerThread: callerThr,
		CalleeCrew: "b", CalleeThread: calleeThr, StopRequested: true}
	w := &fakeWorld{}
	c := newPeerCall(rec, w)
	if isDone(c) {
		t.Fatal("a call with a stop requested was taken for done")
	}
	c.resume(ctx)
	if len(w.stopped) != 1 || w.stopped[0] != calleeThr {
		t.Fatalf("the callee was not asked to stop again: %v", w.stopped)
	}
	c.onCallee(ctx, msg(calleeThr, msgThreadClose, nil, ""))
	if !isDone(c) || w.last().Outcome != lineage.OutcomeCanceled || len(w.answered) != 0 {
		t.Fatalf("record %+v answers %+v", w.last(), w.answered)
	}
}

// A stop requested before the callee's thread was known ends canceled on restart, with nothing to wait for.
func TestARestartedDoorCancelsACallWhoseCalleeNeverStarted(t *testing.T) {
	w := &fakeWorld{}
	c := newPeerCall(lineage.Record{RequestID: callReq, CallerThread: callerThr, StopRequested: true}, w)
	c.resume(context.Background())
	if !isDone(c) || w.last().Outcome != lineage.OutcomeCanceled {
		t.Fatalf("record %+v", w.last())
	}
}

// Once the callee answered, the caller's later close changes nothing.
func TestACallThatEndedIsNotCanceledByALaterClose(t *testing.T) {
	ctx := context.Background()
	c, w := newCall()
	c.onCallee(ctx, calleeStart(calleeThr, callReq))
	c.onCallee(ctx, msg(calleeThr, msgSynthesis, nil, callAnswer))
	c.onCallee(ctx, msg(calleeThr, msgThreadClose, nil, ""))
	c.onCaller(ctx, msg(callerThr, msgThreadClose, nil, ""))
	if len(w.stopped) != 0 || w.last().Outcome != lineage.OutcomeSettled || w.last().StopRequested {
		t.Fatalf("stopped %v, record %+v", w.stopped, w.last())
	}
}

func TestACallTakenUpAgainThatHadEndedFollowsNothing(t *testing.T) {
	w := &fakeWorld{}
	c := newPeerCall(lineage.Record{RequestID: callReq, Outcome: lineage.OutcomeSettled}, w)
	c.onCallee(context.Background(), calleeStart(calleeThr, callReq))
	if len(w.saved) != 0 {
		t.Fatal("an ended call was written again")
	}
}

// A callee that is unavailable ends a call that has no thread, with the reason as the caller's answer.
func TestACalleeThatIsUnavailableEndsACallWithNoThread(t *testing.T) {
	ctx := context.Background()
	c, w := newCall()
	c.onCalleeUnavailable(ctx, "the crew is not ready")
	if !isDone(c) || w.last().Outcome != lineage.OutcomeUnavailable ||
		len(w.answered) != 1 || w.answered[0].outcome != lineage.OutcomeUnavailable {
		t.Fatalf("answers %+v, record %+v", w.answered, w.last())
	}
}

// A callee whose thread began, a call that ended, and a call whose caller closed are not ended unavailable.
func TestACalleeUnavailableDoesNotEndACallThatAlreadyHasAThreadOrAnEnd(t *testing.T) {
	ctx := context.Background()
	began, w := newCall()
	began.onCallee(ctx, calleeStart(calleeThr, callReq))
	began.onCalleeUnavailable(ctx, "gone")
	if isDone(began) || len(w.answered) != 0 {
		t.Fatalf("a call with a callee thread was ended: %+v", w.answered)
	}
	closed, w2 := newCall()
	closed.onCaller(ctx, msg(callerThr, msgThreadClose, nil, ""))
	closed.onCalleeUnavailable(ctx, "gone")
	if w2.last().Outcome != lineage.OutcomeCanceled || len(w2.answered) != 0 {
		t.Fatalf("a canceled call answered: %+v", w2.answered)
	}
}

// A caller that closes while the callee's question is queued takes the question out of the queue and the call ends
// canceled; a question the callee's coordinator already took cannot be taken back, so the call waits for the
// callee's thread to begin and stops it there.
func TestACallerThatClosesRemovesTheQueuedQuestion(t *testing.T) {
	ctx := context.Background()
	c, w := newCall()
	c.onCaller(ctx, msg(callerThr, msgThreadClose, nil, ""))
	if w.dropped != 1 || !isDone(c) || w.last().Outcome != lineage.OutcomeCanceled {
		t.Fatalf("dropped %d, record %+v", w.dropped, w.last())
	}
}

func TestAQuestionTheCalleeAlreadyTookIsStoppedAtTheJoin(t *testing.T) {
	ctx := context.Background()
	c, w := newCall()
	w.taken = true
	c.onCaller(ctx, msg(callerThr, msgThreadClose, nil, ""))
	if isDone(c) || len(w.stopped) != 0 || !w.last().StopRequested {
		t.Fatalf("done %v stopped %v record %+v", isDone(c), w.stopped, w.last())
	}
	c.onCallee(ctx, calleeStart(calleeThr, callReq))
	if len(w.stopped) != 1 || w.stopped[0] != calleeThr {
		t.Fatalf("the callee that began was not stopped: %v", w.stopped)
	}
	c.onCallee(ctx, msg(calleeThr, msgThreadClose, nil, ""))
	if !isDone(c) || w.last().Outcome != lineage.OutcomeCanceled || len(w.answered) != 0 {
		t.Fatalf("record %+v answers %+v", w.last(), w.answered)
	}
}

func TestARestartedDoorRemovesTheQueuedQuestionOfACallWhoseCalleeNeverStarted(t *testing.T) {
	w := &fakeWorld{}
	c := newPeerCall(lineage.Record{RequestID: callReq, CallerThread: callerThr, StopRequested: true}, w)
	c.resume(context.Background())
	if w.dropped != 1 || !isDone(c) {
		t.Fatalf("dropped %d done %v", w.dropped, isDone(c))
	}
}
