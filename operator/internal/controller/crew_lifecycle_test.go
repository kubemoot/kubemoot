package controller

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/events"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/event"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/pkg/secretscreen"
)

const (
	lifecycleNS      = "work"
	lifecycleCrew    = "scratch"
	lifecyclePurpose = "compare two quotes for the move"
)

var lifecycleBase = time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)

type fakeRequester struct {
	asked []string
	err   error
}

func (f *fakeRequester) RequestWriteup(crew *kubemootv1alpha1.Crew, threadID string, _ time.Time) error {
	f.asked = append(f.asked, crew.Name+"/"+threadID)
	return f.err
}

type fakeLedger struct {
	entries [][]string
	err     error
}

func (f *fakeLedger) Namespace() string { return lifecycleNS }
func (f *fakeLedger) AppendAudit(_ context.Context, principal, action string, objects []string) error {
	if f.err != nil {
		return f.err
	}
	if principal != "" || action != ledgerAction {
		return errors.New("an entry is the system's, named " + ledgerAction)
	}
	f.entries = append(f.entries, objects)
	return nil
}

func ephemeralCrewAt(formed time.Time) *kubemootv1alpha1.Crew {
	return &kubemootv1alpha1.Crew{
		ObjectMeta: metav1.ObjectMeta{Name: lifecycleCrew, Namespace: lifecycleNS, CreationTimestamp: metav1.NewTime(formed)},
		Spec: kubemootv1alpha1.CrewSpec{
			Purpose: lifecyclePurpose,
			Lifecycle: &kubemootv1alpha1.CrewLifecycle{Mode: kubemootv1alpha1.CrewLifecycleEphemeral,
				FormerHash: kubemootv1alpha1.HashFormer("alice@example.org")},
		},
	}
}

func at(t time.Time) *metav1.Time { m := metav1.NewTime(t); return &m }

func TestAnEphemeralCrewIsIdleOnlyAfterItsLastThreadSettledForTheWindow(t *testing.T) {
	window := 10 * time.Minute
	s := LifecycleSettings{DefaultIdleWindow: window, MaxThreadAge: 2 * time.Hour}
	cases := []struct {
		name  string
		crew  func() *kubemootv1alpha1.Crew
		now   time.Time
		step  lifecycleStep
		after time.Duration
	}{
		{"formed and never used, inside the window", func() *kubemootv1alpha1.Crew { return ephemeralCrewAt(lifecycleBase) },
			lifecycleBase.Add(4 * time.Minute), stepWait, 6 * time.Minute},
		{"formed and never used, window over", func() *kubemootv1alpha1.Crew { return ephemeralCrewAt(lifecycleBase) },
			lifecycleBase.Add(window), stepAsk, 0},
		{"a thread is open however old the activity", func() *kubemootv1alpha1.Crew {
			c := ephemeralCrewAt(lifecycleBase)
			c.Status.OpenThreads = []kubemootv1alpha1.OpenThread{{ID: "t1", Since: metav1.NewTime(lifecycleBase)}}
			c.Status.LastActivityTime = at(lifecycleBase)
			return c
		}, lifecycleBase.Add(time.Hour), stepWait, time.Hour},
		{"the last turn settled inside the window", func() *kubemootv1alpha1.Crew {
			c := ephemeralCrewAt(lifecycleBase)
			c.Status.LastActivityTime = at(lifecycleBase.Add(30 * time.Minute))
			return c
		}, lifecycleBase.Add(35 * time.Minute), stepWait, 5 * time.Minute},
		{"the last turn settled a window ago", func() *kubemootv1alpha1.Crew {
			c := ephemeralCrewAt(lifecycleBase)
			c.Status.LastActivityTime = at(lifecycleBase.Add(30 * time.Minute))
			return c
		}, lifecycleBase.Add(40 * time.Minute), stepAsk, 0},
		{"activity older than the crew counts from the crew", func() *kubemootv1alpha1.Crew {
			c := ephemeralCrewAt(lifecycleBase)
			c.Status.LastActivityTime = at(lifecycleBase.Add(-time.Hour))
			return c
		}, lifecycleBase.Add(time.Minute), stepWait, 9 * time.Minute},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := decideLifecycle(c.crew(), s, c.now)
			if d.step != c.step || d.after != c.after {
				t.Fatalf("got step %v after %v, want step %v after %v", d.step, d.after, c.step, c.after)
			}
		})
	}
}

func TestTheCrewsOwnWindowBeatsTheOperatorsDefault(t *testing.T) {
	c := ephemeralCrewAt(lifecycleBase)
	s := LifecycleSettings{DefaultIdleWindow: time.Hour}
	if got := s.idleWindow(c); got != time.Hour {
		t.Fatalf("the operator default applies, got %v", got)
	}
	c.Spec.Lifecycle.IdleWindow = &metav1.Duration{Duration: 2 * time.Minute}
	if got := s.idleWindow(c); got != 2*time.Minute {
		t.Fatalf("the crew's window applies, got %v", got)
	}
	c.Spec.Lifecycle.IdleWindow = &metav1.Duration{Duration: -time.Minute}
	if got := (LifecycleSettings{}).idleWindow(c); got != DefaultIdleWindow {
		t.Fatalf("a window that is not positive and no default give the built-in 15 minutes, got %v", got)
	}
}

func TestARetirementEndsOnTheStateOfItsRequestAndOnTheSafetyWindowOnly(t *testing.T) {
	s := LifecycleSettings{WriteupSafetyWindow: time.Hour}
	req := func(mut func(*kubemootv1alpha1.CrewRetirementStatus)) *kubemootv1alpha1.CrewRetirementStatus {
		r := &kubemootv1alpha1.CrewRetirementStatus{ThreadID: "w", RequestedAt: metav1.NewTime(lifecycleBase)}
		mut(r)
		return r
	}
	cases := []struct {
		name    string
		ret     *kubemootv1alpha1.CrewRetirementStatus
		now     time.Time
		step    lifecycleStep
		outcome string
	}{
		{"waiting inside the safety window", req(func(*kubemootv1alpha1.CrewRetirementStatus) {}), lifecycleBase.Add(time.Minute), stepWait, ""},
		{"answered", req(func(r *kubemootv1alpha1.CrewRetirementStatus) { r.WrittenUpAt = at(lifecycleBase) }),
			lifecycleBase.Add(time.Minute), stepEnd, kubemootv1alpha1.CrewOutcomeWriteup},
		{"the thread closed with no answer", req(func(r *kubemootv1alpha1.CrewRetirementStatus) { r.ClosedAt = at(lifecycleBase) }),
			lifecycleBase.Add(time.Minute), stepEnd, kubemootv1alpha1.CrewOutcomeNoWriteup},
		{"the safety window passed", req(func(*kubemootv1alpha1.CrewRetirementStatus) {}), lifecycleBase.Add(time.Hour),
			stepEnd, kubemootv1alpha1.CrewOutcomeNoWriteup},
		{"answered and closed is a write-up", req(func(r *kubemootv1alpha1.CrewRetirementStatus) {
			r.WrittenUpAt, r.ClosedAt = at(lifecycleBase), at(lifecycleBase)
		}), lifecycleBase.Add(time.Minute), stepEnd, kubemootv1alpha1.CrewOutcomeWriteup},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			crew := ephemeralCrewAt(lifecycleBase)
			crew.Status.Retirement = c.ret
			d := decideLifecycle(crew, s, c.now)
			if d.step != c.step || d.outcome != c.outcome {
				t.Fatalf("got step %v outcome %q, want %v %q", d.step, d.outcome, c.step, c.outcome)
			}
		})
	}
}

// lifecycleScene is a reconciler over a fake cluster holding the crew, with a clock the test sets.
type lifecycleScene struct {
	r      *CrewReconciler
	asker  *fakeRequester
	ledger *fakeLedger
	rec    *events.FakeRecorder
	now    time.Time
}

func newLifecycleScene(t *testing.T, crew *kubemootv1alpha1.Crew) *lifecycleScene {
	t.Helper()
	cl := fake.NewClientBuilder().WithScheme(raceScheme(t)).WithObjects(crew).
		WithStatusSubresource(&kubemootv1alpha1.Crew{}).Build()
	sc := &lifecycleScene{asker: &fakeRequester{}, ledger: &fakeLedger{}, rec: events.NewFakeRecorder(16), now: lifecycleBase}
	sc.r = &CrewReconciler{Client: cl, Recorder: sc.rec, retire: sc.asker, Ledger: fixedStore[CrewLedger](sc.ledger),
		Lifecycle: LifecycleSettings{DefaultIdleWindow: 10 * time.Minute, WriteupSafetyWindow: time.Hour},
		now:       func() time.Time { return sc.now }}
	return sc
}

func (sc *lifecycleScene) crew(t *testing.T) *kubemootv1alpha1.Crew {
	t.Helper()
	c := &kubemootv1alpha1.Crew{}
	if err := sc.r.Get(context.Background(), types.NamespacedName{Namespace: lifecycleNS, Name: lifecycleCrew}, c); err != nil {
		t.Fatal(err)
	}
	return c
}

func (sc *lifecycleScene) step(t *testing.T) time.Duration {
	t.Helper()
	res, err := sc.r.reconcileLifecycle(context.Background(), sc.crew(t))
	if err != nil {
		t.Fatal(err)
	}
	return res.RequeueAfter
}

func TestAnIdleCrewIsAskedOnceAndRetiredAfterItsWriteupWithTheLedgerWritten(t *testing.T) {
	sc := newLifecycleScene(t, ephemeralCrewAt(lifecycleBase))
	if after := sc.step(t); after != 10*time.Minute {
		t.Fatalf("a new crew waits for the idle deadline, got %v", after)
	}
	sc.now = lifecycleBase.Add(10 * time.Minute)
	if after := sc.step(t); after != time.Hour || len(sc.asker.asked) != 1 {
		t.Fatalf("an idle crew is asked once and the safety window is the next look: %v, asked %v", after, sc.asker.asked)
	}
	sc.step(t)
	if len(sc.asker.asked) != 1 {
		t.Fatalf("the request is made once: %v", sc.asker.asked)
	}
	c := sc.crew(t)
	c.Status.Retirement.WrittenUpAt = at(sc.now)
	if err := sc.r.Status().Update(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	sc.step(t)
	if err := sc.r.Get(context.Background(), client.ObjectKeyFromObject(c), &kubemootv1alpha1.Crew{}); !apierrors.IsNotFound(err) {
		t.Fatalf("the crew is deleted after its write-up, so the finalizer's promotion runs: %v", err)
	}
	if len(sc.ledger.entries) != 1 || !strings.Contains(strings.Join(sc.ledger.entries[0], " "), "outcome:writeup") {
		t.Fatalf("one ledger entry with the outcome: %v", sc.ledger.entries)
	}
}

func TestACrewThatNeverWritesUpRetiresOnTheSafetyWindowAsNoWriteupAndSaysSo(t *testing.T) {
	sc := newLifecycleScene(t, ephemeralCrewAt(lifecycleBase))
	sc.now = lifecycleBase.Add(10 * time.Minute)
	sc.step(t)
	sc.now = sc.now.Add(time.Hour)
	sc.step(t)
	if len(sc.ledger.entries) != 1 || !strings.Contains(strings.Join(sc.ledger.entries[0], " "), "outcome:no-writeup") {
		t.Fatalf("the ledger keeps the failure signal: %v", sc.ledger.entries)
	}
	var sawWarning bool
	for len(sc.rec.Events) > 0 {
		e := <-sc.rec.Events
		sawWarning = sawWarning || (strings.Contains(e, "Warning") && strings.Contains(e, reasonRetiredNoWrite) && strings.Contains(e, lifecyclePurpose))
	}
	if !sawWarning {
		t.Fatal("a retirement with no write-up is a warning Event that names the purpose")
	}
}

func TestACrewIsKeptWhenItsLedgerEntryCannotBeWritten(t *testing.T) {
	sc := newLifecycleScene(t, ephemeralCrewAt(lifecycleBase))
	sc.now = lifecycleBase.Add(10 * time.Minute)
	sc.step(t)
	c := sc.crew(t)
	c.Status.Retirement.WrittenUpAt = at(sc.now)
	if err := sc.r.Status().Update(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	sc.ledger.err = errors.New("store down")
	if after := sc.step(t); after != ledgerRetry {
		t.Fatalf("a failed ledger write is retried soon, got %v", after)
	}
	if got := sc.crew(t); got.Status.Retirement.LedgerRecordedAt != nil {
		t.Fatal("nothing is recorded as written")
	}
	sc.ledger.err = nil
	sc.step(t)
	if len(sc.ledger.entries) != 1 {
		t.Fatalf("the entry is written once the store answers: %v", sc.ledger.entries)
	}
}

func TestARetirementWithAnEntryAlreadyWrittenDoesNotWriteItAgain(t *testing.T) {
	crew := ephemeralCrewAt(lifecycleBase)
	crew.Status.Retirement = &kubemootv1alpha1.CrewRetirementStatus{ThreadID: "w", RequestedAt: metav1.NewTime(lifecycleBase),
		WrittenUpAt: at(lifecycleBase), LedgerRecordedAt: at(lifecycleBase)}
	sc := newLifecycleScene(t, crew)
	sc.step(t)
	if len(sc.ledger.entries) != 0 {
		t.Fatalf("a crew whose entry exists, but is not yet deleted, is not entered twice: %v", sc.ledger.entries)
	}
}

func TestWithNoStoreTheRetirementKeepsTheEventAlone(t *testing.T) {
	sc := newLifecycleScene(t, ephemeralCrewAt(lifecycleBase))
	sc.r.Ledger = nil
	sc.now = lifecycleBase.Add(10 * time.Minute)
	sc.step(t)
	sc.now = sc.now.Add(2 * time.Hour)
	sc.step(t)
	if err := sc.r.Get(context.Background(), types.NamespacedName{Namespace: lifecycleNS, Name: lifecycleCrew}, &kubemootv1alpha1.Crew{}); !apierrors.IsNotFound(err) {
		t.Fatalf("the crew still retires: %v", err)
	}
}

func TestAStandingCrewAndACrewWithoutABusAreNeverRetired(t *testing.T) {
	standing := ephemeralCrewAt(lifecycleBase)
	standing.Spec.Lifecycle = nil
	sc := newLifecycleScene(t, standing)
	sc.now = lifecycleBase.Add(1000 * time.Hour)
	sc.step(t)
	if len(sc.asker.asked) != 0 {
		t.Fatal("a standing crew is never asked to write up")
	}
	sc = newLifecycleScene(t, ephemeralCrewAt(lifecycleBase))
	sc.r.retire = nil
	sc.now = lifecycleBase.Add(1000 * time.Hour)
	sc.step(t)
	if sc.crew(t).Status.Retirement != nil {
		t.Fatal("with no bus nothing records activity, so no crew is called idle")
	}
}

func TestAFailedRequestStillLeavesTheRetirementToTheSafetyWindow(t *testing.T) {
	sc := newLifecycleScene(t, ephemeralCrewAt(lifecycleBase))
	sc.asker.err = errors.New("bus down")
	sc.now = lifecycleBase.Add(10 * time.Minute)
	if after := sc.step(t); after != time.Hour {
		t.Fatalf("got %v", after)
	}
	if sc.crew(t).Status.Retirement == nil {
		t.Fatal("the request is recorded, so it is not made twice")
	}
}

func TestEndingARetirementThatWasNeverRequestedIsRefused(t *testing.T) {
	sc := newLifecycleScene(t, ephemeralCrewAt(lifecycleBase))
	if _, err := sc.r.endRetirement(context.Background(), sc.crew(t), kubemootv1alpha1.CrewOutcomeWriteup, sc.now); err == nil {
		t.Fatal("a crew nobody asked is not deleted")
	}
	if err := sc.r.Get(context.Background(), types.NamespacedName{Namespace: lifecycleNS, Name: lifecycleCrew}, &kubemootv1alpha1.Crew{}); err != nil {
		t.Fatal(err)
	}
}

func ledgerFixture(principal string) ledgerEntry {
	return ledgerEntry{Crew: lifecycleCrew, Purpose: lifecyclePurpose, FormedAt: lifecycleBase,
		RetiredAt: lifecycleBase.Add(time.Hour), FormerHash: kubemootv1alpha1.HashFormer(principal), Outcome: "writeup"}
}

func TestALedgerEntryIsIdsTheStoreAccepts(t *testing.T) {
	objects := ledgerFixture("alice@example.org").objects()
	if len(objects) > 32 {
		t.Fatalf("the store takes 32 objects, got %d", len(objects))
	}
	for _, o := range objects {
		if o == "" || len(o) > 256 || strings.ContainsAny(o, " \t\n") {
			t.Errorf("object %q is not an id the audit trail accepts", o)
		}
	}
	if _, found := secretscreen.Find(strings.Join(objects, " ")); found {
		t.Errorf("the store would refuse the entry as a credential: %v", objects)
	}
}

func TestALedgerEntryKeepsNeitherTheFormerNorThePurposeInClear(t *testing.T) {
	const principal = "alice@example.org"
	joined := strings.Join(ledgerFixture(principal).objects(), " ")
	if strings.Contains(joined, principal) || strings.Contains(joined, "quotes") {
		t.Errorf("the principal and the purpose are digests, not text: %s", joined)
	}
	if !strings.Contains(joined, "former-sha256:"+kubemootv1alpha1.HashFormer(principal)) {
		t.Errorf("the former's hash is kept: %s", joined)
	}
}

func TestACrewFormedWithNoFormerHasNoFormerId(t *testing.T) {
	e := ledgerFixture("x")
	e.FormerHash = ""
	for _, o := range e.objects() {
		if strings.HasPrefix(o, ledgerKeyFormer) {
			t.Errorf("a crew formed with no former has no former id: %s", o)
		}
	}
}

type recordedPublish struct {
	subject string
	payload map[string]any
}

type fakeBus struct{ sent []recordedPublish }

func (f *fakeBus) Publish(subject string, payload interface{}) error {
	f.sent = append(f.sent, recordedPublish{subject, payload.(map[string]any)})
	return nil
}

func requestOf(t *testing.T) recordedPublish {
	t.Helper()
	b := &fakeBus{}
	req := busRetireRequester{publisherIn: func(ns string) busPublisher {
		if ns != lifecycleNS {
			t.Errorf("published through the account of %q", ns)
		}
		return b
	}}
	if err := req.RequestWriteup(ephemeralCrewAt(lifecycleBase), "thread-1", lifecycleBase); err != nil {
		t.Fatal(err)
	}
	if len(b.sent) != 1 {
		t.Fatalf("sent %+v", b.sent)
	}
	return b.sent[0]
}

func TestTheRetireRequestIsAThreadStartOnTheCoordinatorsChannel(t *testing.T) {
	sent := requestOf(t)
	if sent.subject != "kubemoot.discuss."+lifecycleNS+"."+lifecycleCrew+".broadcast.thread-1" {
		t.Fatalf("subject %s", sent.subject)
	}
	m := sent.payload
	if m["messageType"] != "thread_start" || m["threadId"] != "thread-1" || m["agentName"] != retireSender {
		t.Fatalf("message %v", m)
	}
}

func TestTheRetireRequestIsADLWithThePurposeAndAddressedToTheCrew(t *testing.T) {
	sent := requestOf(t)
	m := sent.payload
	if text, _ := m["content"].(string); !strings.Contains(text, lifecyclePurpose) || !strings.HasPrefix(text, "DEFINE COMPONENT") {
		t.Fatalf("the request is ADL and carries the purpose: %v", m["content"])
	}
	if meta, _ := m["metadata"].(map[string]any); meta["crew"] != lifecycleCrew || meta["namespace"] != lifecycleNS {
		t.Fatalf("the request is addressed to the crew: %v", m["metadata"])
	}
}

func TestWithNoBusTheRetireRequestIsANoOp(t *testing.T) {
	if err := (busRetireRequester{}).RequestWriteup(ephemeralCrewAt(lifecycleBase), "x", lifecycleBase); err != nil {
		t.Fatalf("with no bus the request is a no-op: %v", err)
	}
}

func TestSettingsFallBackToTheBuiltInWindows(t *testing.T) {
	if got := (LifecycleSettings{}).safetyWindow(); got != DefaultWriteupSafetyWindow {
		t.Fatalf("got %v", got)
	}
	if got := (LifecycleSettings{WriteupSafetyWindow: time.Minute}).safetyWindow(); got != time.Minute {
		t.Fatalf("got %v", got)
	}
}

// fakeActivity is the tracker's word on whether a crew's status is current.
type fakeActivity struct{ caughtUp bool }

func (f *fakeActivity) Is(string, string) bool            { return f.caughtUp }
func (f *fakeActivity) Events() <-chan event.GenericEvent { return nil }

func TestACrewWhoseStatusHasNotCaughtUpWithTheBusIsLeftAlone(t *testing.T) {
	// After a restart the status is as old as its last write and a backlog of settle signals may wait.
	crew := ephemeralCrewAt(lifecycleBase)
	crew.Status.LastActivityTime = at(lifecycleBase)
	sc := newLifecycleScene(t, crew)
	act := &fakeActivity{}
	sc.r.Activity = act
	sc.now = lifecycleBase.Add(24 * time.Hour)
	if after := sc.step(t); after != 0 || len(sc.asker.asked) != 0 || sc.crew(t).Status.Retirement != nil {
		t.Fatalf("a crew behind the bus is neither asked nor ended: %v %v", after, sc.asker.asked)
	}
	act.caughtUp = true
	sc.step(t)
	if len(sc.asker.asked) != 1 {
		t.Fatalf("once it has caught up, the idle crew is asked: %v", sc.asker.asked)
	}
}

func TestActivityAfterTheAskCancelsTheRetirementAndSaysSo(t *testing.T) {
	sc := newLifecycleScene(t, ephemeralCrewAt(lifecycleBase))
	sc.now = lifecycleBase.Add(10 * time.Minute)
	sc.step(t) // asked
	c := sc.crew(t)
	c.Status.LastActivityTime = at(sc.now.Add(time.Minute)) // a person came back
	if err := sc.r.Status().Update(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	sc.now = sc.now.Add(2 * time.Minute)
	sc.step(t)
	if got := sc.crew(t); got.Status.Retirement != nil {
		t.Fatalf("the retirement is cancelled: %+v", got.Status.Retirement)
	}
	var saw bool
	for len(sc.rec.Events) > 0 {
		saw = saw || strings.Contains(<-sc.rec.Events, reasonRetireCancelled)
	}
	if !saw {
		t.Fatal("the cancellation is an Event")
	}
	if len(sc.ledger.entries) != 0 {
		t.Fatalf("a crew that was used is not in the ledger: %v", sc.ledger.entries)
	}
}

func TestTheWriteupThreadAloneNeverCancelsTheRetirement(t *testing.T) {
	sc := newLifecycleScene(t, ephemeralCrewAt(lifecycleBase))
	sc.now = lifecycleBase.Add(10 * time.Minute)
	sc.step(t)
	c := sc.crew(t)
	c.Status.LastActivityTime = at(lifecycleBase.Add(5 * time.Minute)) // before the ask
	c.Status.Retirement.WrittenUpAt = at(sc.now)
	if err := sc.r.Status().Update(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	sc.step(t)
	if len(sc.ledger.entries) != 1 {
		t.Fatalf("the answered retirement ends: %v", sc.ledger.entries)
	}
}

func TestAnOpenThreadHoldsTheCrewOnlyUpToTheMaxThreadAge(t *testing.T) {
	s := LifecycleSettings{DefaultIdleWindow: time.Minute, MaxThreadAge: 2 * time.Hour}
	crew := ephemeralCrewAt(lifecycleBase)
	crew.Status.OpenThreads = []kubemootv1alpha1.OpenThread{{ID: "lost", Since: metav1.NewTime(lifecycleBase)}}
	crew.Status.LastActivityTime = at(lifecycleBase)
	if d := decideLifecycle(crew, s, lifecycleBase.Add(119*time.Minute)); d.step != stepWait || d.stale != 0 {
		t.Fatalf("a young thread holds the crew: %+v", d)
	}
	if d := decideLifecycle(crew, s, lifecycleBase.Add(121*time.Minute)); d.step != stepAsk || d.stale != 1 {
		t.Fatalf("an old thread is taken as lost and counted: %+v", d)
	}
}

func TestMoreThreadsThanTheListHoldsKeepTheCrewBusy(t *testing.T) {
	s := LifecycleSettings{DefaultIdleWindow: time.Minute, MaxThreadAge: 2 * time.Hour}
	crew := ephemeralCrewAt(lifecycleBase)
	crew.Status.OpenThreadsOverflow = 3
	crew.Status.LastActivityTime = at(lifecycleBase)
	if d := decideLifecycle(crew, s, lifecycleBase.Add(time.Hour)); d.step != stepWait {
		t.Fatalf("overflow reads as busy: %+v", d)
	}
}

func TestAStaleThreadIsAWarningEvent(t *testing.T) {
	crew := ephemeralCrewAt(lifecycleBase)
	crew.Status.OpenThreads = []kubemootv1alpha1.OpenThread{{ID: "lost", Since: metav1.NewTime(lifecycleBase)}}
	crew.Status.LastActivityTime = at(lifecycleBase)
	sc := newLifecycleScene(t, crew)
	sc.r.Lifecycle.MaxThreadAge = time.Hour
	sc.now = lifecycleBase.Add(3 * time.Hour)
	sc.step(t)
	e := <-sc.rec.Events
	if !strings.Contains(e, "Warning") || !strings.Contains(e, reasonStaleThread) {
		t.Fatalf("got %q", e)
	}
	if got := sc.crew(t).Status.OpenThreads; len(got) != 0 {
		t.Fatalf("the lost thread is dropped from the status, so the warning is made once: %v", got)
	}
	sc.step(t)
	for len(sc.rec.Events) > 0 {
		if strings.Contains(<-sc.rec.Events, reasonStaleThread) {
			t.Fatal("the warning repeated")
		}
	}
}

func TestDroppingStaleThreadsClearsAnOldOverflowToo(t *testing.T) {
	crew := ephemeralCrewAt(lifecycleBase)
	crew.Status.OpenThreadsOverflow = 4
	crew.Status.LastActivityTime = at(lifecycleBase)
	dropStaleThreads(crew, LifecycleSettings{MaxThreadAge: time.Hour}, lifecycleBase.Add(2*time.Hour))
	if crew.Status.OpenThreadsOverflow != 0 {
		t.Fatalf("overflow %d", crew.Status.OpenThreadsOverflow)
	}
}

func TestMaxThreadAgeFallsBackToTheBuiltInDefault(t *testing.T) {
	if (LifecycleSettings{}).maxThreadAge() != DefaultMaxThreadAge || (LifecycleSettings{MaxThreadAge: time.Minute}).maxThreadAge() != time.Minute {
		t.Fatal("the age is the setting, else the default")
	}
}

func TestTheCrewsStatusWriteKeepsWhatTheTrackerRecorded(t *testing.T) {
	crew := ephemeralCrewAt(lifecycleBase)
	crew.Status.LastActivityTime = at(lifecycleBase.Add(time.Minute))
	crew.Status.OpenThreads = []kubemootv1alpha1.OpenThread{{ID: "t1", Since: metav1.NewTime(lifecycleBase)}}
	crew.Status.OpenThreadsOverflow = 2
	sc := newLifecycleScene(t, crew)
	read := sc.crew(t)
	if _, err := sc.r.updateAssessedStatus(context.Background(), read, crewAssessment{phase: "Ready", ready: true}); err != nil {
		t.Fatal(err)
	}
	got := sc.crew(t).Status
	if got.LastActivityTime == nil || len(got.OpenThreads) != 1 || got.OpenThreadsOverflow != 2 || got.Phase != "Ready" {
		t.Fatalf("the assessment keeps the tracker's fields: %+v", got)
	}
}

func TestACrewStatusWriteOverATrackerWriteConflictsInsteadOfOverwriting(t *testing.T) {
	sc := newLifecycleScene(t, ephemeralCrewAt(lifecycleBase))
	stale := sc.crew(t)
	fresh := sc.crew(t)
	fresh.Status.LastActivityTime = at(lifecycleBase.Add(time.Minute)) // the tracker wrote after the read
	if err := sc.r.Status().Update(context.Background(), fresh); err != nil {
		t.Fatal(err)
	}
	if _, err := sc.r.updateAssessedStatus(context.Background(), stale, crewAssessment{phase: "Ready", ready: true}); !apierrors.IsConflict(err) {
		t.Fatalf("a stale status write is refused, so the tracker's activity is never lost: %v", err)
	}
	if sc.crew(t).Status.LastActivityTime == nil {
		t.Fatal("the tracker's write stands")
	}
}
