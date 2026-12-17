package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	authorizationv1 "k8s.io/api/authorization/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"

	"github.com/kubemoot/kubemoot/operator/pkg/bus"
	"github.com/kubemoot/kubemoot/operator/pkg/identity"
)

const (
	askerPerson = "person-ann"
	otherPerson = "person-bob"
	adminMoot   = "moot-a"
)

type fakeRecruitments struct {
	mu      sync.Mutex
	records map[string]*Recruitment
	decided map[string][2]string
	err     error
}

func (f *fakeRecruitments) List(context.Context) ([]Recruitment, error) {
	if f.err != nil {
		return nil, f.err
	}
	out := []Recruitment{}
	for _, r := range f.records {
		out = append(out, *r)
	}
	return out, nil
}

func (f *fakeRecruitments) Get(_ context.Context, name string) (Recruitment, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return Recruitment{}, f.err
	}
	r, ok := f.records[name]
	if !ok {
		return Recruitment{}, ErrRecruitmentNotFound
	}
	return *r, nil
}

func (f *fakeRecruitments) EndConversation(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.err
	}
	for _, r := range f.records {
		if r.ConversationID == id {
			r.Ended = true
		}
	}
	return nil
}

func (f *fakeRecruitments) Decide(_ context.Context, name, outcome, approver string, _ time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	r := f.records[name]
	if r.Decided || r.Phase != phaseNeedsAnswer {
		return ErrRecruitmentDecided
	}
	r.Decided = true
	f.decided[name] = [2]string{outcome, approver}
	return nil
}

// allowsUpdate is an authorizer that says yes to update on the Moot and records what it was asked.
type allowsUpdate struct {
	asked *authorizationv1.ResourceAttributes
}

func (a allowsUpdate) Allowed(_ context.Context, id *identity.Identity, at authorizationv1.ResourceAttributes) (bool, error) {
	*a.asked = at
	return id.Subject == "admin", nil
}

func waiting(name, mode, person string) *Recruitment {
	return &Recruitment{Name: name, Crew: "alpha", Phase: phaseNeedsAnswer, ApprovalMode: mode,
		RequesterHash: digestOf(person), Moot: adminMoot}
}

func person(id string) identity.Caller {
	return identity.Caller{Principal: bus.Principal{Kind: bus.PrincipalKindSubscriber, ID: id},
		Identity: &identity.Identity{Subject: id}}
}

func doorWith(f *fakeRecruitments, asked *authorizationv1.ResourceAttributes) *Handler {
	h := NewHandler(nil, "team").WithRecruitments(f)
	h.authz = allowsUpdate{asked}
	return h
}

func decide(h *Handler, caller identity.Caller, name, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/v1/recruitments/"+name+"/decision", strings.NewReader(body))
	req.SetPathValue("id", name)
	req = req.WithContext(identity.WithCaller(req.Context(), caller))
	rec := httptest.NewRecorder()
	h.decideRecruitment(rec, req)
	return rec
}

func newFake(rs ...*Recruitment) *fakeRecruitments {
	f := &fakeRecruitments{records: map[string]*Recruitment{}, decided: map[string][2]string{}}
	for _, r := range rs {
		f.records[r.Name] = r
	}
	return f
}

func TestOnlyTheAskerDecidesAnAskerRequestAndTheDecisionCarriesDigests(t *testing.T) {
	f := newFake(waiting("alpha-req1", modeAsker, askerPerson))
	h := doorWith(f, new(authorizationv1.ResourceAttributes))
	if got := decide(h, person(otherPerson), "alpha-req1", `{"outcome":"approve"}`).Code; got != http.StatusNotFound {
		t.Errorf("another person: %d, want 404", got)
	}
	if got := decide(h, identity.AnonymousCaller(), "alpha-req1", `{"outcome":"approve"}`).Code; got != http.StatusNotFound {
		t.Errorf("anonymous: %d, want 404", got)
	}
	if got := decide(h, person(askerPerson), "alpha-req1", `{"outcome":"approve"}`).Code; got != http.StatusAccepted {
		t.Fatalf("the asker: %d, want 202", got)
	}
	if d := f.decided["alpha-req1"]; d[0] != "approve" || d[1] != digestOf(askerPerson) {
		t.Errorf("decision %v", d)
	}
	if got := decide(h, person(askerPerson), "alpha-req1", `{"outcome":"decline"}`).Code; got != http.StatusConflict {
		t.Errorf("a second decision: %d, want 409", got)
	}
}

func TestAdminModeAsksTheClusterForUpdateOnTheMoot(t *testing.T) {
	asked := new(authorizationv1.ResourceAttributes)
	f := newFake(waiting("alpha-req2", modeAdmin, askerPerson))
	h := doorWith(f, asked)
	if got := decide(h, person(askerPerson), "alpha-req2", `{"outcome":"decline"}`).Code; got != http.StatusNotFound {
		t.Errorf("the asker is no admin: %d, want 404", got)
	}
	if got := decide(h, person("admin"), "alpha-req2", `{"outcome":"decline"}`).Code; got != http.StatusAccepted {
		t.Fatalf("an admin: %d, want 202", got)
	}
	if asked.Verb != "update" || asked.Resource != "moots" || asked.Name != adminMoot || asked.Namespace != "team" {
		t.Errorf("asked %+v", *asked)
	}
}

func TestDecisionRefusesWhatIsNotADecision(t *testing.T) {
	f := newFake(waiting("alpha-req3", modeAsker, askerPerson), &Recruitment{Name: "alpha-req4", Phase: "Ready"})
	h := doorWith(f, new(authorizationv1.ResourceAttributes))
	cases := []struct {
		name, body string
		want       int
	}{
		{"alpha-req3", `{"outcome":"maybe"}`, http.StatusBadRequest},
		{"alpha-req3", `not json`, http.StatusBadRequest},
		{"missing", `{"outcome":"approve"}`, http.StatusNotFound},
		{"alpha-req4", `{"outcome":"approve"}`, http.StatusNotFound},
	}
	for _, c := range cases {
		if got := decide(h, person(askerPerson), c.name, c.body).Code; got != c.want {
			t.Errorf("%s %s: %d, want %d", c.name, c.body, got, c.want)
		}
	}
	if len(f.decided) != 0 {
		t.Errorf("decided %v", f.decided)
	}
	f.err = context.DeadlineExceeded
	if got := decide(h, person(askerPerson), "alpha-req3", `{"outcome":"approve"}`).Code; got != http.StatusServiceUnavailable {
		t.Errorf("a store that is down: %d, want 503", got)
	}
	if got := decide(NewHandler(nil, "team"), person(askerPerson), "x", `{"outcome":"approve"}`).Code; got != http.StatusServiceUnavailable {
		t.Errorf("no store: %d, want 503", got)
	}
}

func TestListShowsOnlyWhatTheCallerMayDecide(t *testing.T) {
	f := newFake(waiting("alpha-a", modeAsker, askerPerson), waiting("alpha-b", modeAsker, otherPerson),
		&Recruitment{Name: "alpha-c", Phase: "Ready", ApprovalMode: modeAsker, RequesterHash: digestOf(askerPerson)})
	h := doorWith(f, new(authorizationv1.ResourceAttributes))
	req := httptest.NewRequest(http.MethodGet, "/api/v1/recruitments", nil)
	req = req.WithContext(identity.WithCaller(req.Context(), person(askerPerson)))
	rec := httptest.NewRecorder()
	h.listRecruitments(rec, req)
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, "alpha-a") || strings.Contains(body, "alpha-b") || strings.Contains(body, "alpha-c") {
		t.Errorf("%d %s", rec.Code, body)
	}
	if strings.Contains(body, digestOf(askerPerson)) {
		t.Errorf("the list shows a digest: %s", body)
	}
}

func recruitmentObject(name, conversation string) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "kubemoot.ai/v1alpha1", "kind": "Recruitment",
		"metadata": map[string]any{"name": name, "namespace": "ns"},
		"spec":     map[string]any{"conversationId": conversation},
	}}
}

// EndConversation patches the status of the Recruitments of that conversation and leaves the others.
func TestKubeRecruitmentsEndsOnlyTheConversationsRecruitments(t *testing.T) {
	scheme := runtime.NewScheme()
	client := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(scheme,
		map[schema.GroupVersionResource]string{recruitmentsGVR: "RecruitmentList"},
		recruitmentObject("mine", "c1"), recruitmentObject("theirs", "c2"))
	store := NewKubeRecruitments(client, "ns")
	if err := store.EndConversation(context.Background(), "c1"); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]bool{"mine": true, "theirs": false} {
		got, err := store.Get(context.Background(), name)
		if err != nil || got.Ended != want {
			t.Errorf("%s ended %v (%v), want %v", name, got.Ended, err, want)
		}
	}
}
