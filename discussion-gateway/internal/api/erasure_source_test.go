package api

import (
	"context"
	"slices"
	"testing"
)

const conversationX = "conv-x"

// A fact's source is the discussion's thread id, or the conversation id when the turn had no
// thread, so a conversation's erasure asks the store about both.
func TestAConversationsErasureAsksTheStoreAboutItsThreadsAndItsOwnID(t *testing.T) {
	store := newFakeStore()
	store.produced["t1"], store.produced[conversationX], store.produced["t9"] = 2, 1, 5
	e := (&eraser{id: conversationX}).withStore(store)
	e.memory(context.Background(), []string{"t1", "t2"})
	want := []string{"erase-conversation " + conversationX, "erase-conversation t1", "erase-conversation t2"}
	if got := store.called(); !slices.Equal(got, want) {
		t.Errorf("the store was asked %v, want %v", got, want)
	}
	if e.report.Deleted.MemoryFacts != 3 || len(e.report.Failed) != 0 {
		t.Errorf("report %+v", e.report)
	}
	if store.producedBy("t9") != 5 {
		t.Error("another conversation's facts were erased")
	}
}

func TestAConversationsErasureReportsAStoreItCouldNotReach(t *testing.T) {
	store := newFakeStore()
	store.breakIt()
	e := (&eraser{id: conversationX}).withStore(store)
	e.memory(context.Background(), []string{"t1"})
	if len(e.report.Failed) == 0 {
		t.Error("an unreachable store must be reported so the delete is repeated")
	}
}

func TestAnInstallWithNoStoreHasNoMemoryToErase(t *testing.T) {
	e := &eraser{id: conversationX}
	e.memory(context.Background(), []string{"t1"})
	if len(e.report.Failed) != 0 || e.report.Deleted.MemoryFacts != 0 {
		t.Errorf("report %+v", e.report)
	}
}
