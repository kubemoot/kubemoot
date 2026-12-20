package liaison

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

type staticLister struct {
	crews       []Crew
	unavailable []string
	err         error
}

func (l staticLister) List(context.Context, string) (Listing, error) {
	return Listing{Crews: l.crews, Unavailable: l.unavailable}, l.err
}

func synthesisEvents() []string {
	return []string{
		`{"type":"connected"}`,
		`{"type":"finding","agent":"k8s-tooler","signal":"agree","summary":"private"}`,
		`{"type":"finding","agent":"obs-tooler","signal":"concern","summary":"private"}`,
		`{"type":"synthesis","content":"The capital of France is Paris."}`,
		`{"type":"done"}`,
	}
}

func newTestService(t *testing.T, f *fakeGateway, maxInflight int) *Service {
	t.Helper()
	crews := staticLister{crews: []Crew{{Name: testCrew, Namespace: testCrew, Ready: true}, {Name: dupCrew, Namespace: "a"}, {Name: dupCrew, Namespace: "b"}}}
	return NewService(crews, NewGatewayAt(f.resolve), NewStore(time.Hour), maxInflight)
}

func settle(t *testing.T, svc *Service, ticket string) TicketView {
	t.Helper()
	tk, ok := svc.tickets.Get(ticket)
	if !ok {
		t.Fatalf("ticket %s missing", ticket)
	}
	select {
	case <-tk.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("ticket never settled")
	}
	return tk.Snapshot()
}

func TestAskWithWaitReturnsAnswer(t *testing.T) {
	f := newFakeGateway(synthesisEvents()...)
	defer f.srv.Close()
	svc := newTestService(t, f, 2)

	res, out, err := svc.Ask(context.Background(), nil, AskInput{Crew: testCrew, Question: testQuestion, WaitSeconds: sec(5)})
	if err != nil || res != nil {
		t.Fatalf("Ask: res=%v err=%v", res, err)
	}
	if out.State != StateAnswered || !strings.Contains(out.Answer, "Paris") || out.Contributions != 2 || out.Hint != "" {
		t.Fatalf("answered output: %+v", out)
	}
	// Nothing private crosses the boundary.
	for _, word := range []string{"k8s-tooler", "obs-tooler", "agree", "concern", "private"} {
		if strings.Contains(out.Answer, word) {
			t.Fatalf("answer leaks %q", word)
		}
	}
}

func TestAskThenGetAnswer(t *testing.T) {
	f := newFakeGateway(synthesisEvents()...)
	defer f.srv.Close()
	svc := newTestService(t, f, 2)

	_, out, _ := svc.Ask(context.Background(), nil, AskInput{Crew: testCrew, Question: testQuestion, WaitSeconds: sec(0)})
	if out.ID == "" || out.Hint != wantHintPending {
		t.Fatalf("pending output should carry a ticket and the YDY hint: %+v", out)
	}
	settle(t, svc, out.ID)
	res, got, _ := svc.GetAnswer(context.Background(), nil, GetAnswerInput{Ticket: out.ID})
	if res != nil || got.State != StateAnswered || !strings.Contains(got.Answer, "Paris") || got.Hint != "" {
		t.Fatalf("get_answer: res=%v out=%+v", res, got)
	}
}

func TestGetAnswerUnknownTicket(t *testing.T) {
	f := newFakeGateway()
	defer f.srv.Close()
	svc := newTestService(t, f, 1)
	res, _, err := svc.GetAnswer(context.Background(), nil, GetAnswerInput{Ticket: "nope"})
	if err != nil || res == nil || !res.IsError {
		t.Fatalf("want tool error, got res=%v err=%v", res, err)
	}
}

func TestAskValidation(t *testing.T) {
	f := newFakeGateway()
	defer f.srv.Close()
	svc := newTestService(t, f, 1)
	cases := map[string]AskInput{
		"empty question": {Crew: testCrew},
		"unknown crew":   {Crew: "ghost", Question: "q"},
		"ambiguous crew": {Crew: dupCrew, Question: "q"},
	}
	for name, in := range cases {
		res, _, err := svc.Ask(context.Background(), nil, in)
		if err != nil || res == nil || !res.IsError {
			t.Errorf("%s: want tool error, got res=%v err=%v", name, res, err)
		}
	}
	if got := f.asked(); len(got) != 0 {
		t.Fatalf("invalid asks reached the gateway: %v", got)
	}
}

func TestAskAmbiguityResolvedByNamespace(t *testing.T) {
	f := newFakeGateway(synthesisEvents()...)
	defer f.srv.Close()
	svc := newTestService(t, f, 1)
	res, out, _ := svc.Ask(context.Background(), nil, AskInput{Crew: dupCrew, Namespace: "b", Question: "q", WaitSeconds: sec(5)})
	if res != nil || out.Namespace != "b" || out.State != StateAnswered {
		t.Fatalf("namespaced ask: res=%v out=%+v", res, out)
	}
}

// The ask tool's optional timeZone argument reaches the gateway with the question.
func TestAskForwardsTheAskersTimeZone(t *testing.T) {
	f := newFakeGateway(synthesisEvents()...)
	defer f.srv.Close()
	svc := newTestService(t, f, 1)
	for _, in := range []AskInput{
		{Crew: testCrew, Question: "q", TimeZone: "Asia/Tokyo", WaitSeconds: sec(5)},
		{Crew: testCrew, Question: "q2", TimeZone: "Nowhere/Land", WaitSeconds: sec(5)},
		{Crew: testCrew, Question: "q3", WaitSeconds: sec(5)},
	} {
		if res, _, err := svc.Ask(context.Background(), nil, in); err != nil || res != nil {
			t.Fatalf("ask %q: res=%v err=%v", in.Question, res, err)
		}
	}
	got := f.askedZones()
	if len(got) != 3 || got[0] != "Asia/Tokyo" || got[1] != "" || got[2] != "" {
		t.Fatalf("zones the gateway received: %q", got)
	}
}

// The in-flight slot is free before the ticket reads as settled, so an asker that has just seen
// an answer, or a failure, can ask again at once.
func TestTheSlotIsFreeOnceTheTicketIsSettled(t *testing.T) {
	for name, events := range map[string][]string{
		"answered": synthesisEvents(),
		"errored":  {`{"type":"error","error":"no stream"}`},
		"done":     {`{"type":"connected"}`, `{"type":"done"}`},
	} {
		f := newFakeGateway(events...)
		svc := newTestService(t, f, 1)
		for i := 0; i < 5; i++ {
			_, out, err := svc.Ask(context.Background(), nil, AskInput{Crew: testCrew, Question: "q", WaitSeconds: sec(5)})
			if err != nil || strings.Contains(out.Error, "limit") || len(svc.inflight) != 0 {
				t.Fatalf("%s ask %d: err=%v out=%+v inflight=%d", name, i, err, out, len(svc.inflight))
			}
		}
		f.srv.Close()
	}
}

func TestAskInflightLimit(t *testing.T) {
	// A stream that never synthesizes keeps its slot until the follower's deadline.
	f := newFakeGateway(`{"type":"connected"}`)
	defer f.srv.Close()
	svc := newTestService(t, f, 1)
	svc.gateway = NewGatewayAt(func(namespace, crew string) string { return f.resolve(namespace, crew) })

	// Hold the single slot by taking it directly, as a running discussion would.
	svc.inflight <- struct{}{}
	res, _, _ := svc.Ask(context.Background(), nil, AskInput{Crew: testCrew, Question: "q", WaitSeconds: sec(0)})
	if res == nil || !res.IsError || !strings.Contains(textOf(res), "limit") {
		t.Fatalf("want limit error, got %v", res)
	}
	<-svc.inflight
}

func TestFollowFailsWithoutSynthesis(t *testing.T) {
	f := newFakeGateway(`{"type":"connected"}`, `{"type":"done"}`)
	defer f.srv.Close()
	svc := newTestService(t, f, 1)
	_, out, _ := svc.Ask(context.Background(), nil, AskInput{Crew: testCrew, Question: "q", WaitSeconds: sec(0)})
	v := settle(t, svc, out.ID)
	if v.State != StateFailed || !strings.Contains(v.Error, "without a synthesis") {
		t.Fatalf("want failed ticket, got %+v", v)
	}
	// The slot is free again.
	select {
	case svc.inflight <- struct{}{}:
		<-svc.inflight
	default:
		t.Fatal("in-flight slot not released")
	}
}

func TestFollowReportsGatewayError(t *testing.T) {
	f := newFakeGateway(`{"type":"error","error":"Discussion stream not available"}`)
	defer f.srv.Close()
	svc := newTestService(t, f, 1)
	_, out, _ := svc.Ask(context.Background(), nil, AskInput{Crew: testCrew, Question: "q", WaitSeconds: sec(5)})
	if out.State != StateFailed || out.Error != "Discussion stream not available" {
		t.Fatalf("want gateway error surfaced, got %+v", out)
	}
}

func TestListCrewsError(t *testing.T) {
	svc := NewService(staticLister{err: errors.New("boom")}, NewGateway(), NewStore(time.Hour), 1)
	res, _, err := svc.ListCrews(context.Background(), nil, ListCrewsInput{})
	if err != nil || res == nil || !res.IsError {
		t.Fatalf("want tool error, got res=%v err=%v", res, err)
	}
}

const sameQuestion = "same?"

func sec(n int) *int { return &n }

func TestWaitForBounds(t *testing.T) {
	if waitFor(nil) != defaultWait || waitFor(sec(0)) != 0 || waitFor(sec(-3)) != 0 || waitFor(sec(10)) != 10*time.Second || waitFor(sec(9999)) != maxWait {
		t.Fatal("waitFor bounds")
	}
}

func TestAskRejoinsOnlyWithTheTicket(t *testing.T) {
	f := newFakeGateway(`{"type":"connected"}`) // never settles within the test
	defer f.srv.Close()
	svc := newTestService(t, f, 4)
	ask := func(in AskInput) AskOutput {
		in.Crew, in.WaitSeconds = testCrew, sec(0)
		_, out, _ := svc.Ask(context.Background(), nil, in)
		return out
	}
	first := ask(AskInput{Question: sameQuestion})
	retry := ask(AskInput{Question: "  same?  ", Ticket: first.ID})
	if first.ID == "" || retry.ID != first.ID {
		t.Fatalf("a retry with the ticket started a new discussion: %s vs %s", first.ID, retry.ID)
	}
	stranger := ask(AskInput{Question: sameQuestion})
	if stranger.ID == first.ID {
		t.Fatal("the same question without the ticket joined another client's discussion")
	}
	wrong := ask(AskInput{Question: sameQuestion, Ticket: "0123456789abcdef0123456789abcdef"})
	if wrong.ID == first.ID || wrong.ID == stranger.ID {
		t.Fatal("a guessed ticket id joined a discussion")
	}
	other := ask(AskInput{Question: "different?", Ticket: first.ID})
	if other.ID == first.ID {
		t.Fatal("a different question reused the ticket")
	}
	if got := f.asked(); len(got) != 4 {
		t.Fatalf("gateway asked %d times, want 4", len(got))
	}
}

func TestGetAnswerLongPolls(t *testing.T) {
	f := newFakeGateway(synthesisEvents()...)
	defer f.srv.Close()
	svc := newTestService(t, f, 1)
	_, out, _ := svc.Ask(context.Background(), nil, AskInput{Crew: testCrew, Question: "q", WaitSeconds: sec(0)})
	start := time.Now()
	_, got, _ := svc.GetAnswer(context.Background(), nil, GetAnswerInput{Ticket: out.ID, WaitSeconds: sec(10)})
	if got.State != StateAnswered || time.Since(start) > 5*time.Second {
		t.Fatalf("long poll should return as soon as the answer exists: %+v after %s", got, time.Since(start))
	}
}
