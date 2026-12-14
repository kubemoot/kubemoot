package crewactivity

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/pkg/bus"
	"github.com/kubemoot/kubemoot/operator/pkg/crewscope"
)

const (
	trackedNS   = "work"
	trackedCrew = "scratch"
	standingOne = "pilot"
)

var formedAt = base.Add(-time.Hour)

func followed(formed time.Time) CrewLister {
	return func(context.Context) ([]Followed, error) {
		return []Followed{{Scope: crewscope.Scope{Namespace: trackedNS, Crew: trackedCrew}, Formed: formed}}, nil
	}
}

func subjectOf(crew, thread string) string {
	return fmt.Sprintf("kubemoot.discuss.%s.%s.broadcast.%s", trackedNS, crew, thread)
}

func wire(kind, thread, ts string) []byte {
	b, _ := json.Marshal(map[string]any{"messageId": kind + thread + ts, "threadId": thread, "agentName": "x",
		"messageType": kind, "timestamp": ts})
	return b
}

func trackerOf(t *testing.T, crews ...*kubemootv1alpha1.Crew) (*Tracker, client.Client) {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := kubemootv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	b := fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&kubemootv1alpha1.Crew{})
	for _, c := range crews {
		b = b.WithObjects(c)
	}
	cl := b.Build()
	return &Tracker{Client: cl, Now: func() time.Time { return base }}, cl
}

func crewOf(name string, ephemeral bool) *kubemootv1alpha1.Crew {
	c := &kubemootv1alpha1.Crew{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: trackedNS}}
	if ephemeral {
		c.Spec.Purpose = "p"
		c.Spec.Lifecycle = &kubemootv1alpha1.CrewLifecycle{Mode: kubemootv1alpha1.CrewLifecycleEphemeral}
	}
	return c
}

func read(t *testing.T, cl client.Client, name string) *kubemootv1alpha1.Crew {
	t.Helper()
	c := &kubemootv1alpha1.Crew{}
	if err := cl.Get(context.Background(), types.NamespacedName{Namespace: trackedNS, Name: name}, c); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestTheTrackerRecordsAnEphemeralCrewsSettledTurn(t *testing.T) {
	tr, cl := trackerOf(t, crewOf(trackedCrew, true))
	ctx := context.Background()
	if err := tr.Record(ctx, subjectOf(trackedCrew, threadOne), wire("thread_start", threadOne, "2026-12-14T10:00:00Z")); err != nil {
		t.Fatal(err)
	}
	if got := read(t, cl, trackedCrew); len(got.Status.OpenThreads) != 1 {
		t.Fatalf("open %v", got.Status.OpenThreads)
	}
	if err := tr.Record(ctx, subjectOf(trackedCrew, threadOne), wire("thread_close", threadOne, "2026-12-14T10:05:00Z")); err != nil {
		t.Fatal(err)
	}
	got := read(t, cl, trackedCrew)
	if len(got.Status.OpenThreads) != 0 || !got.Status.LastActivityTime.Time.Equal(base.Add(5*time.Minute)) {
		t.Fatalf("status %+v", got.Status)
	}
}

func TestTheTrackerWritesNothingForAStandingCrewOrAnUnknownOne(t *testing.T) {
	tr, cl := trackerOf(t, crewOf(standingOne, false))
	ctx := context.Background()
	if err := tr.Record(ctx, subjectOf(standingOne, threadOne), wire("thread_start", threadOne, "2026-12-14T10:00:00Z")); err != nil {
		t.Fatal(err)
	}
	if got := read(t, cl, standingOne); got.Status.LastActivityTime != nil || len(got.Status.OpenThreads) != 0 {
		t.Fatalf("a standing crew's status is not written: %+v", got.Status)
	}
	if err := tr.Record(ctx, subjectOf("gone", threadOne), wire("thread_start", threadOne, "2026-12-14T10:00:00Z")); err != nil {
		t.Fatalf("a crew that is gone is not an error: %v", err)
	}
}

func TestTheTrackerRefusesWhatItCannotRead(t *testing.T) {
	tr, _ := trackerOf(t, crewOf(trackedCrew, true))
	ctx := context.Background()
	if err := tr.Record(ctx, subjectOf(trackedCrew, threadOne), []byte("not json")); err == nil {
		t.Error("a body that is not a message is refused")
	}
	if err := tr.Record(ctx, "kubemoot.discuss.short", wire("thread_start", threadOne, "")); err == nil {
		t.Error("a subject that names no crew is refused")
	}
}

func TestAMessageWithNoTimeIsStampedWithTheClock(t *testing.T) {
	tr, cl := trackerOf(t, crewOf(trackedCrew, true))
	if err := tr.Record(context.Background(), subjectOf(trackedCrew, threadOne), wire("thread_close", threadOne, "later")); err != nil {
		t.Fatal(err)
	}
	if got := read(t, cl, trackedCrew); !got.Status.LastActivityTime.Time.Equal(base) {
		t.Fatalf("last activity %v", got.Status.LastActivityTime)
	}
}

func TestConcurrentMessagesOfOneCrewAllLand(t *testing.T) {
	tr, cl := trackerOf(t, crewOf(trackedCrew, true))
	const threads = 8
	var wg sync.WaitGroup
	for i := 0; i < threads; i++ {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			if err := tr.Record(context.Background(), subjectOf(trackedCrew, id), wire("thread_start", id, "2026-12-14T10:00:00Z")); err != nil {
				t.Error(err)
			}
		}(fmt.Sprintf("t%d", i))
	}
	wg.Wait()
	if got := read(t, cl, trackedCrew); len(got.Status.OpenThreads) != threads {
		t.Fatalf("open %v", got.Status.OpenThreads)
	}
}

func TestTheTrackerIsIdleWithoutABus(t *testing.T) {
	tr := &Tracker{}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error)
	go func() { done <- tr.Start(ctx) }()
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if !tr.NeedLeaderElection() {
		t.Fatal("one operator records")
	}
}

func TestSyncFollowsTheCrewsListedAndNothingWhenTheListFails(t *testing.T) {
	tr := &Tracker{Subscribers: func(string) Subscriber { return nil }, Crews: func(context.Context) ([]Followed, error) {
		return nil, fmt.Errorf("api down")
	}}
	tr.subs = map[crewscope.Scope]*nats.Subscription{}
	tr.sync(context.Background())
	if len(tr.subs) != 0 {
		t.Fatal("a failed listing follows nothing and drops nothing")
	}
}

type fakeSubscriber struct {
	stream, subject, durable string
	handler                  nats.MsgHandler
	since                    time.Time
}

func (f *fakeSubscriber) SubscribeDurableSince(stream, subject, durable string, since time.Time, h nats.MsgHandler) (*nats.Subscription, error) {
	f.stream, f.subject, f.durable, f.handler, f.since = stream, subject, durable, h, since
	return nil, nil
}

func TestTheTrackerFollowsACrewsDiscussionThroughOneStableDurable(t *testing.T) {
	tr, cl := trackerOf(t, crewOf(trackedCrew, true))
	sub := &fakeSubscriber{}
	tr.Subscribers = func(string) Subscriber { return sub }
	tr.Crews = followed(formedAt)
	tr.subs = map[crewscope.Scope]*nats.Subscription{}
	tr.sync(context.Background())
	if sub.durable != DurableName || sub.stream != bus.DiscussStream(trackedCrew) ||
		sub.subject != "kubemoot.discuss."+trackedNS+"."+trackedCrew+".>" {
		t.Fatalf("subscribed %+v", sub)
	}
	sub.handler(&nats.Msg{Subject: subjectOf(trackedCrew, threadOne), Data: wire("thread_start", threadOne, "2026-12-14T10:00:00Z")})
	if got := read(t, cl, trackedCrew); len(got.Status.OpenThreads) != 1 {
		t.Fatalf("the handler records the message: %+v", got.Status)
	}
	sub.handler(&nats.Msg{Subject: "bad", Data: []byte("{")})
}

func TestNoSubscriberForANamespaceFollowsNothing(t *testing.T) {
	tr, _ := trackerOf(t)
	tr.Subscribers = func(string) Subscriber { return nil }
	sub, err := tr.subscribe(context.Background(), crewscope.Scope{Namespace: trackedNS, Crew: trackedCrew}, formedAt)
	if sub != nil || err != nil {
		t.Fatalf("got %v %v", sub, err)
	}
}

func TestANewCrewsConsumerStartsAtTheCrewsCreation(t *testing.T) {
	tr, _ := trackerOf(t, crewOf(trackedCrew, true))
	sub := &fakeSubscriber{}
	tr.Subscribers = func(string) Subscriber { return sub }
	tr.Crews = followed(formedAt)
	tr.subs = map[crewscope.Scope]*nats.Subscription{}
	tr.sync(context.Background())
	if !sub.since.Equal(formedAt) {
		t.Fatalf("the consumer starts at %v, not at the crew's creation %v: the first messages would be missed", sub.since, formedAt)
	}
}

func catchUpTracker(t *testing.T, pending uint64, after uint64) (*Tracker, *fakeSubscriber, *CaughtUp) {
	t.Helper()
	tr, _ := trackerOf(t, crewOf(trackedCrew, true))
	sub := &fakeSubscriber{}
	cu := NewCaughtUp()
	tr.Subscribers = func(string) Subscriber { return sub }
	tr.Crews = followed(formedAt)
	tr.CaughtUp = cu
	tr.pending = func(*nats.Subscription) (uint64, error) { return pending, nil }
	tr.pendingAfter = func(*nats.Msg) (uint64, error) { return after, nil }
	tr.subs = map[crewscope.Scope]*nats.Subscription{}
	return tr, sub, cu
}

func TestACrewWithABacklogIsNotCaughtUpUntilTheBacklogIsRead(t *testing.T) {
	tr, sub, cu := catchUpTracker(t, 2, 1)
	tr.sync(context.Background())
	if cu.Is(trackedNS, trackedCrew) {
		t.Fatal("a backlog is unread: the status cannot be trusted")
	}
	sub.handler(&nats.Msg{Subject: subjectOf(trackedCrew, threadOne), Data: wire("thread_start", threadOne, "2026-12-14T10:00:00Z")})
	if cu.Is(trackedNS, trackedCrew) {
		t.Fatal("a message with another behind it is not the end of the backlog")
	}
	tr.pendingAfter = func(*nats.Msg) (uint64, error) { return 0, nil }
	sub.handler(&nats.Msg{Subject: subjectOf(trackedCrew, threadOne), Data: wire("thread_close", threadOne, "2026-12-14T10:01:00Z")})
	if !cu.Is(trackedNS, trackedCrew) {
		t.Fatal("the last message of the backlog catches the crew up")
	}
	select {
	case e := <-cu.Events():
		if e.Object.GetName() != trackedCrew {
			t.Fatalf("woke %v", e.Object)
		}
	default:
		t.Fatal("catching up wakes the crew's reconcile")
	}
}

func TestACrewWithNothingToReadIsCaughtUpAtOnce(t *testing.T) {
	tr, _, cu := catchUpTracker(t, 0, 0)
	tr.sync(context.Background())
	if !cu.Is(trackedNS, trackedCrew) {
		t.Fatal("an empty consumer has nothing to wait for")
	}
	cu.Mark(crewscope.Scope{Namespace: trackedNS, Crew: trackedCrew}) // again: no second wake
	if len(cu.Events()) != 1 {
		t.Fatalf("wakes %d", len(cu.Events()))
	}
}

func TestACrewThatStopsBeingFollowedIsNotCaughtUp(t *testing.T) {
	tr, _, cu := catchUpTracker(t, 0, 0)
	tr.sync(context.Background())
	tr.Crews = func(context.Context) ([]Followed, error) { return nil, nil }
	tr.subs[crewscope.Scope{Namespace: trackedNS, Crew: trackedCrew}] = &nats.Subscription{}
	tr.sync(context.Background())
	if cu.Is(trackedNS, trackedCrew) {
		t.Fatal("a crew that is not followed is not known to be current")
	}
}

// failingReader fails its first reads, then reads through.
type failingReader struct {
	client.Reader
	failures int
}

func (f *failingReader) Get(ctx context.Context, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
	if f.failures > 0 {
		f.failures--
		return fmt.Errorf("api unavailable")
	}
	return f.Reader.Get(ctx, key, obj, opts...)
}

func TestAMessageThatFailsToRecordIsNotCaughtUpUntilItIsRecorded(t *testing.T) {
	tr, sub, cu := catchUpTracker(t, 1, 0)
	tr.Reader = &failingReader{Reader: tr.Client, failures: 1}
	tr.sync(context.Background())
	msg := &nats.Msg{Subject: subjectOf(trackedCrew, threadOne), Data: wire("thread_start", threadOne, "2026-12-14T10:00:00Z")}
	sub.handler(msg)
	if cu.Is(trackedNS, trackedCrew) {
		t.Fatal("a message that was not recorded must not mark the crew caught up")
	}
	sub.handler(msg) // the redelivery
	if !cu.Is(trackedNS, trackedCrew) {
		t.Fatal("recorded, and the last one: caught up")
	}
	if got := read(t, tr.Client, trackedCrew); len(got.Status.OpenThreads) != 1 {
		t.Fatalf("the status has the thread: %+v", got.Status)
	}
}

func TestAnUnreadableMessageIsSkippedNotRetried(t *testing.T) {
	tr, sub, cu := catchUpTracker(t, 1, 0)
	tr.sync(context.Background())
	sub.handler(&nats.Msg{Subject: "bad", Data: []byte("{")})
	if !cu.Is(trackedNS, trackedCrew) {
		t.Fatal("no redelivery can fix it, so it does not hold the crew behind")
	}
}

func TestTheRetireRequestRecordedBeforeTheCacheSeesTheRetirementDoesNotCancelIt(t *testing.T) {
	crew := crewOf(trackedCrew, true)
	crew.Status.Retirement = &kubemootv1alpha1.CrewRetirementStatus{ThreadID: retireID, RequestedAt: metav1.NewTime(base)}
	tr, cl := trackerOf(t, crew)
	stale := crewOf(trackedCrew, true) // what the cache still holds: no retirement
	staleClient, _ := trackerOf(t, stale)
	tr.Client = &splitClient{Client: cl, reads: staleClient.Client}
	tr.Reader = cl // the API reader sees the retirement
	data, _ := json.Marshal(map[string]any{"messageId": "m", "threadId": retireID, "agentName": RetireSender,
		"messageType": "thread_start", "timestamp": "2026-12-14T10:00:00Z", "metadata": map[string]any{"kind": RetireKind}})
	if err := tr.Record(context.Background(), subjectOf(trackedCrew, retireID), data); err != nil {
		t.Fatal(err)
	}
	if got := read(t, cl, trackedCrew); got.Status.LastActivityTime != nil || len(got.Status.OpenThreads) != 0 {
		t.Fatalf("the request counted as the crew's use: %+v", got.Status)
	}
}

// splitClient reads from a stale cache and writes to the real one.
type splitClient struct {
	client.Client
	reads client.Reader
}

func (s *splitClient) Get(ctx context.Context, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
	return s.reads.Get(ctx, key, obj, opts...)
}

func TestAConsumerDeletedOnTheServerIsFollowedAgain(t *testing.T) {
	tr, sub, cu := catchUpTracker(t, 0, 0)
	live := &nats.Subscription{}
	scope := crewscope.Scope{Namespace: trackedNS, Crew: trackedCrew}
	tr.subs[scope] = live
	cu.Mark(scope)
	tr.pending = func(*nats.Subscription) (uint64, error) { return 0, nats.ErrConsumerNotFound }
	tr.sync(context.Background())
	if sub.handler == nil || tr.subs[scope] == live {
		t.Fatal("the dead subscription is dropped and the crew subscribed again")
	}
	if cu.Is(trackedNS, trackedCrew) {
		t.Fatal("a crew whose consumer was lost is behind until its new consumer is read")
	}
}
