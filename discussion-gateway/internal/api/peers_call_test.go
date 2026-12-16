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

// The caller's thread closing ends the call: the callee is stopped, the record says canceled, and the
// callee's late answer is dropped, since nobody is there to read it.
func TestTheCallersCloseStopsTheCalleeAndDropsItsAnswer(t *testing.T) {
	ctx := context.Background()
	c, w := newCall()
	c.onCallee(ctx, calleeStart(calleeThr, callReq))
	c.onCaller(ctx, msg(otherThr, msgThreadClose, nil, ""))
	if len(w.stopped) != 0 {
		t.Fatal("another thread's close stopped the callee")
	}
	c.onCaller(ctx, msg(callerThr, msgSynthesis, nil, "mid"))
	if len(w.stopped) != 0 {
		t.Fatal("a message that is not the close stopped the callee")
	}
	c.onCaller(ctx, msg(callerThr, msgThreadClose, nil, ""))
	if len(w.stopped) != 1 || w.stopped[0] != calleeThr || w.last().Outcome != lineage.OutcomeCanceled {
		t.Fatalf("stopped %v, record %+v", w.stopped, w.last())
	}
	c.onCaller(ctx, msg(callerThr, msgThreadClose, nil, ""))
	if len(w.stopped) != 1 {
		t.Fatal("a second close stopped the callee again")
	}
	c.onCallee(ctx, msg(calleeThr, msgSynthesis, nil, callAnswer))
	c.onCallee(ctx, msg(calleeThr, msgThreadClose, nil, ""))
	if len(w.answered) != 0 || !isDone(c) {
		t.Fatalf("an answer went to a closed thread: %+v", w.answered)
	}
}

// A caller that closed before the callee's thread began stops it the moment it joins.
func TestACallerThatClosedBeforeTheCalleeBeganStopsItAtTheJoin(t *testing.T) {
	ctx := context.Background()
	c, w := newCall()
	c.onCaller(ctx, msg(callerThr, msgThreadClose, nil, ""))
	if len(w.stopped) != 0 || isDone(c) {
		t.Fatalf("nothing of the callee is running yet: %v", w.stopped)
	}
	c.onCallee(ctx, calleeStart(calleeThr, callReq))
	if len(w.stopped) != 1 || w.last().CalleeThread != calleeThr || w.last().Outcome != lineage.OutcomeCanceled {
		t.Fatalf("stopped %v, record %+v", w.stopped, w.last())
	}
	c.onCallee(ctx, msg(calleeThr, msgThreadClose, nil, ""))
	if !isDone(c) || len(w.answered) != 0 {
		t.Fatal("the call did not end with the callee's close")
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
	if len(w.stopped) != 0 || w.last().Outcome != lineage.OutcomeSettled {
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
