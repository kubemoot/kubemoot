package crewactivity

import (
	"fmt"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/pkg/bus"
)

const (
	threadOne = "t1"
	threadTwo = "t2"
	retireID  = "retire"
)

var base = time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)

func message(kind bus.DiscussionMessageMessageType, thread, from string) *bus.DiscussionMessage {
	return &bus.DiscussionMessage{MessageType: kind, ThreadID: thread, AgentName: from}
}

func TestAThreadIsOpenFromItsStartToItsClose(t *testing.T) {
	var s kubemootv1alpha1.CrewStatus
	if !Apply(&s, message(bus.DiscussionMessageMessageTypeThreadStart, threadOne, "gateway"), base) {
		t.Fatal("a start changes the status")
	}
	Apply(&s, message(bus.DiscussionMessageMessageTypeThreadStart, threadTwo, "gateway"), base.Add(time.Second))
	if len(s.OpenThreads) != 2 {
		t.Fatalf("open %v", s.OpenThreads)
	}
	Apply(&s, message(bus.DiscussionMessageMessageTypeThreadClose, threadOne, "coordinator"), base.Add(time.Minute))
	if len(s.OpenThreads) != 1 || s.OpenThreads[0].ID != threadTwo {
		t.Fatalf("open %v", s.OpenThreads)
	}
	if !s.LastActivityTime.Time.Equal(base.Add(time.Minute)) {
		t.Fatalf("last activity %v", s.LastActivityTime)
	}
}

func TestOnlyAPersonsReplyReopensAThread(t *testing.T) {
	var s kubemootv1alpha1.CrewStatus
	if Apply(&s, message(bus.DiscussionMessageMessageTypeReply, threadOne, "scout"), base) || len(s.OpenThreads) != 0 {
		t.Fatal("an agent's reply is not a new turn")
	}
	Apply(&s, message(bus.DiscussionMessageMessageTypeReply, threadOne, humanSender), base)
	if len(s.OpenThreads) != 1 {
		t.Fatalf("a person's reply opens the thread again: %v", s.OpenThreads)
	}
}

func TestMessagesThatNeitherOpenNorSettleChangeNothing(t *testing.T) {
	var s kubemootv1alpha1.CrewStatus
	for _, k := range []bus.DiscussionMessageMessageType{bus.DiscussionMessageMessageTypeHeartbeat, bus.DiscussionMessageMessageTypeAgree,
		bus.DiscussionMessageMessageTypeConcern, bus.DiscussionMessageMessageTypeEvaluating, "", "unknown"} {
		if Apply(&s, message(k, threadOne, "scout"), base) {
			t.Errorf("%q changed the status", k)
		}
	}
	if s.LastActivityTime != nil || len(s.OpenThreads) != 0 {
		t.Fatalf("status %+v", s)
	}
}

func TestRedeliveryChangesNothingTheSecondTime(t *testing.T) {
	var s kubemootv1alpha1.CrewStatus
	start := message(bus.DiscussionMessageMessageTypeThreadStart, threadOne, "gateway")
	closing := message(bus.DiscussionMessageMessageTypeThreadClose, threadOne, "coordinator")
	at := base.Add(1500 * time.Millisecond)
	for _, m := range []*bus.DiscussionMessage{start, closing} {
		Apply(&s, m, at)
		if Apply(&s, m, at) {
			t.Errorf("%s applied twice changed the status", m.MessageType)
		}
	}
}

func TestLastActivityNeverMovesBack(t *testing.T) {
	var s kubemootv1alpha1.CrewStatus
	Apply(&s, message(bus.DiscussionMessageMessageTypeThreadClose, threadOne, "c"), base.Add(time.Hour))
	if Apply(&s, message(bus.DiscussionMessageMessageTypeThreadClose, threadTwo, "c"), base) {
		t.Fatal("an older close changed the status")
	}
	if !s.LastActivityTime.Time.Equal(base.Add(time.Hour)) {
		t.Fatalf("last activity %v", s.LastActivityTime)
	}
}

func retiring() kubemootv1alpha1.CrewStatus {
	return kubemootv1alpha1.CrewStatus{Retirement: &kubemootv1alpha1.CrewRetirementStatus{ThreadID: retireID, RequestedAt: metav1.NewTime(base)}}
}

func TestOnlyTheRetireThreadRecordsTheWriteup(t *testing.T) {
	s := retiring()
	if Apply(&s, message(bus.DiscussionMessageMessageTypeSynthesis, threadOne, "coordinator"), base) {
		t.Fatal("another thread's synthesis is not the write-up")
	}
	if !Apply(&s, message(bus.DiscussionMessageMessageTypeSynthesis, retireID, "coordinator"), base.Add(time.Minute)) || s.Retirement.WrittenUpAt == nil {
		t.Fatal("the retire thread's synthesis is the write-up")
	}
	if s.Retirement.ClosedAt != nil {
		t.Fatal("an answer is not a close")
	}
	Apply(&s, message(bus.DiscussionMessageMessageTypeThreadClose, retireID, "coordinator"), base.Add(2*time.Minute))
	if s.Retirement.ClosedAt == nil {
		t.Fatal("the close of the retire thread is recorded")
	}
}

func TestTheWriteupThreadIsNeverTheCrewsActivity(t *testing.T) {
	s := retiring()
	for _, k := range []bus.DiscussionMessageMessageType{bus.DiscussionMessageMessageTypeThreadStart,
		bus.DiscussionMessageMessageTypeSynthesis, bus.DiscussionMessageMessageTypeThreadClose} {
		Apply(&s, message(k, retireID, "coordinator"), base.Add(time.Hour))
	}
	if s.LastActivityTime != nil || len(s.OpenThreads) != 0 || s.OpenThreadsOverflow != 0 {
		t.Fatalf("the write-up counted as activity: %+v", s)
	}
}

func TestAnotherThreadAfterTheRequestIsActivity(t *testing.T) {
	s := retiring()
	Apply(&s, message(bus.DiscussionMessageMessageTypeThreadStart, threadOne, "gateway"), base.Add(time.Minute))
	if len(s.OpenThreads) != 1 || s.LastActivityTime == nil || s.Retirement == nil {
		t.Fatalf("status %+v", s)
	}
}

func TestASynthesisWithNoRetirementInProgressIsIgnored(t *testing.T) {
	var s kubemootv1alpha1.CrewStatus
	if Apply(&s, message(bus.DiscussionMessageMessageTypeSynthesis, retireID, "coordinator"), base) || s.Retirement != nil {
		t.Fatal("a crew that is not retiring has no write-up to record")
	}
}

func startMany(s *kubemootv1alpha1.CrewStatus, n int) {
	for i := 0; i < n; i++ {
		Apply(s, message(bus.DiscussionMessageMessageTypeThreadStart, fmt.Sprintf("t%d", i), "g"), base)
	}
}

func TestMoreOpenThreadsThanTheListHoldsAreCountedNotLost(t *testing.T) {
	var s kubemootv1alpha1.CrewStatus
	startMany(&s, maxOpenThreads+5)
	if len(s.OpenThreads) != maxOpenThreads || s.OpenThreadsOverflow != 5 {
		t.Fatalf("listed %d, overflow %d", len(s.OpenThreads), s.OpenThreadsOverflow)
	}
}

func TestACloseForAnUnknownThreadChangesNoCount(t *testing.T) {
	var s kubemootv1alpha1.CrewStatus
	startMany(&s, maxOpenThreads+2)
	for _, id := range []string{"never-seen", "t0", "t0"} { // a late close, a real one, a redelivered one
		Apply(&s, message(bus.DiscussionMessageMessageTypeThreadClose, id, "c"), base.Add(time.Minute))
	}
	if s.OpenThreadsOverflow != 2 || len(s.OpenThreads) != maxOpenThreads-1 {
		t.Fatalf("listed %d, overflow %d: only a listed thread's close removes it", len(s.OpenThreads), s.OpenThreadsOverflow)
	}
}

func TestTheRetireRequestIsNeverTheCrewsActivity(t *testing.T) {
	var s kubemootv1alpha1.CrewStatus // the status does not show the retirement yet
	m := message(bus.DiscussionMessageMessageTypeThreadStart, retireID, RetireSender)
	m.Metadata = bus.DiscussionMessageMetadata{"kind": RetireKind}
	if Apply(&s, m, base) || s.LastActivityTime != nil || len(s.OpenThreads) != 0 {
		t.Fatalf("the operator's request counted as use: %+v", s)
	}
	m.AgentName = "scout" // an agent that claims the kind is not the operator
	if !Apply(&s, m, base) {
		t.Fatal("only the operator's own request is exempt")
	}
}
