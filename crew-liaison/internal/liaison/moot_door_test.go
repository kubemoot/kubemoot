package liaison

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/pkg/identity"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

// fixedDoors says where each namespace's Moot door is; a namespace not named has no Moot.
type fixedDoors map[string]string

func (f fixedDoors) Address(_ context.Context, ns string) (string, error) { return f[ns], nil }
func (f fixedDoors) Moots(context.Context) (map[string]string, error)     { return f, nil }

// fakeMootDoor imitates a Moot's door: it lists crews and conversations and takes asks that name
// a crew, and remembers what each request carried.
type fakeMootDoor struct {
	srv *httptest.Server
	mu  sync.Mutex
	// calls are "<METHOD> <path>" of each request, auths the Authorization header of each.
	calls []string
	auths []string
	crews string
}

func newFakeMootDoor() *fakeMootDoor {
	f := &fakeMootDoor{crews: twoCrews}
	note := func(r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.calls = append(f.calls, r.Method+" "+r.URL.RequestURI())
		f.auths = append(f.auths, r.Header.Get("Authorization"))
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/crews", func(w http.ResponseWriter, r *http.Request) {
		note(r)
		_, _ = fmt.Fprint(w, f.crews)
	})
	mux.HandleFunc("GET /api/v1/conversations", func(w http.ResponseWriter, r *http.Request) {
		note(r)
		_, _ = fmt.Fprint(w, `{"conversations":[`+
			`{"conversationId":"c1","question":"q1","startedAt":"2026-12-01T10:00:00Z","lastTurnAt":"2026-12-01T10:05:00Z","turns":2,"crews":["alpha","beta"]}]}`)
	})
	mux.HandleFunc("POST /api/v1/discussions/{crew}", func(w http.ResponseWriter, r *http.Request) {
		note(r)
		_, _ = fmt.Fprint(w, `{"conversationId":"conv-moot"}`)
	})
	mux.HandleFunc("GET /api/v1/discussions/{crew}/{conv}/stream", func(w http.ResponseWriter, r *http.Request) {
		note(r)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, "data: {\"type\":\"synthesis\",\"content\":\"the answer\"}\n\n")
	})
	f.srv = httptest.NewServer(mux)
	return f
}

func (f *fakeMootDoor) seen() ([]string, []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...), append([]string(nil), f.auths...)
}

// Names and addresses the Moot door tests share.
const (
	crewAlpha    = "alpha"
	crewBeta     = "beta"
	guideName    = "guide"
	pilotName    = "pilot"
	plainDoor    = "http://moot-door.ns.svc.cluster.local"
	externalDoor = "https://gw.example.org/api/v1/namespaces/ns"
	twoCrews     = `{"crews":[{"name":"alpha","description":"the first","ready":true},{"name":"beta","ready":false}]}`
)

// audienceOf reads the audience a hop assertion was made for.
func audienceOf(t *testing.T, token string) string {
	t.Helper()
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("not a JWT: %q", token)
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatal(err)
	}
	var claims struct {
		Aud any `json:"aud"`
	}
	if err := json.Unmarshal(raw, &claims); err != nil {
		t.Fatal(err)
	}
	if list, ok := claims.Aud.([]any); ok && len(list) == 1 {
		return fmt.Sprint(list[0])
	}
	return fmt.Sprint(claims.Aud)
}

func asJane(t *testing.T) context.Context {
	t.Helper()
	signer, _ := hopKeyPair(t)
	return withAsserter(context.Background(), signer, &identity.Identity{Subject: janeUser})
}

// doorGateway is a gateway whose Moot doors are the servers the tests started: the address a
// Moot publishes is used as it is, where the real gateway only follows in-cluster Services.
func doorGateway(doors Doors) *Gateway {
	g := NewGateway().WithDoors(doors)
	g.doorURL = func(address, _ string) string { return address }
	return g
}

func TestAskInAMootGoesToTheDoorAndNamesTheCrew(t *testing.T) {
	door := newFakeMootDoor()
	defer door.srv.Close()
	g := doorGateway(fixedDoors{"ns": door.srv.URL})
	svc := NewService(staticLister{crews: []Crew{{Name: crewBeta, Namespace: "ns", Moot: mootName, Ready: true}}}, g, NewStore(time.Hour), 1)
	ctx := asJane(t)

	_, out, err := svc.Ask(ctx, nil, AskInput{Crew: crewBeta, Question: "why?"})
	if err != nil || out.State != StateAnswered {
		t.Fatalf("ask: %+v %v", out, err)
	}
	calls, auths := door.seen()
	if len(calls) < 2 || calls[0] != "POST /api/v1/discussions/beta" || calls[1] != "GET /api/v1/discussions/beta/conv-moot/stream" {
		t.Fatalf("calls %v", calls)
	}
	for _, a := range auths[:2] {
		if got := audienceOf(t, strings.TrimPrefix(a, "Bearer ")); got != identity.HopAudience("ns", crewBeta) {
			t.Errorf("the hop is for %q, the door expects the crew's audience", got)
		}
	}
}

func TestMootCrewsAreListedFromTheDoorWithTheMootAudience(t *testing.T) {
	door := newFakeMootDoor()
	defer door.srv.Close()
	g := doorGateway(fixedDoors{"ns": door.srv.URL})

	crews, err := g.MootCrews(asJane(t), "ns")
	if err != nil || len(crews) != 2 {
		t.Fatalf("%+v %v", crews, err)
	}
	if crews[0] != (Crew{Name: crewAlpha, Namespace: "ns", Moot: mootName, Description: "the first", Ready: true}) || crews[1].Ready {
		t.Fatalf("%+v", crews)
	}
	calls, auths := door.seen()
	if calls[0] != "GET /api/v1/crews" || audienceOf(t, strings.TrimPrefix(auths[0], "Bearer ")) != identity.HopMootAudience("ns") {
		t.Fatalf("listing carried %v %v", calls, auths)
	}
}

func TestMootCrewsPassTheCallersOwnTokenThrough(t *testing.T) {
	door := newFakeMootDoor()
	defer door.srv.Close()
	g := doorGateway(fixedDoors{"ns": door.srv.URL})
	ctx := context.WithValue(context.Background(), credentialKey{}, "kube-token")
	if _, err := g.MootCrews(ctx, "ns"); err != nil {
		t.Fatal(err)
	}
	if _, auths := door.seen(); auths[0] != "Bearer kube-token" {
		t.Fatalf("auth %q", auths[0])
	}
}

func TestMootCrewsRefusedByTheDoorAreAnError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "no", http.StatusForbidden) }))
	defer srv.Close()
	if _, err := doorGateway(fixedDoors{"ns": srv.URL}).MootCrews(context.Background(), "ns"); err == nil ||
		!strings.Contains(err.Error(), "403") {
		t.Fatalf("%v", err)
	}
	if _, err := doorGateway(fixedDoors{}).MootCrews(context.Background(), "ns"); err == nil {
		t.Fatal("a namespace with no Moot has no door to list")
	}
}

func TestNoMootKeepsThePerCrewGateway(t *testing.T) {
	g := NewGateway().WithDoors(fixedDoors{"other": "http://moot-door.other.svc.cluster.local"})
	got, err := g.crewURL(context.Background(), "ns", "pilot")
	if err != nil || got != "http://pilot-discussion.ns.svc/api/v1/discussions/pilot" {
		t.Fatalf("%q %v", got, err)
	}
	got, err = g.crewURL(context.Background(), "other", "pilot")
	if err != nil || got != "http://moot-door.other.svc.cluster.local/api/v1/discussions/pilot" {
		t.Fatalf("%q %v", got, err)
	}
}

func TestADoorThatCannotBeFoundIsNeverTreatedAsNoMoot(t *testing.T) {
	g := NewGateway().WithDoors(NewDoors(failingReader{}))
	if _, err := g.crewURL(context.Background(), "ns", "pilot"); err == nil {
		t.Fatal("a failed read of the Moot must not fall back to a crew gateway")
	}
}

func TestTheDoorIsAnInClusterServiceOfTheMootsNamespaceOverTheLiaisonsScheme(t *testing.T) {
	for _, c := range []struct{ address, scheme, want string }{
		{plainDoor, schemeHTTPS, "https://moot-door.ns.svc.cluster.local"},
		{plainDoor + "/", schemeHTTP, plainDoor},
		{"https://front.ns.svc", schemeHTTP, "http://front.ns.svc"},
		{"http://front.ns.svc:8080/x?y#z", schemeHTTPS, "https://front.ns.svc"},
		// The address of a shared Gateway's route is not followed: the namespace's door Service is.
		{externalDoor, schemeHTTPS, "https://moot-door.ns.svc"},
	} {
		if got := inClusterDoor(c.address, "ns", c.scheme); got != c.want {
			t.Errorf("%s as %s: %q, want %q", c.address, c.scheme, got, c.want)
		}
	}
}

// A Moot's status that names another host, another namespace, another scheme or a user never
// sends a credential there: the liaison reaches the namespace's door Service instead.
func TestATamperedDoorAddressNeverReceivesACredential(t *testing.T) {
	for _, address := range []string{
		"https://evil.example.org", "http://moot-door.other.svc.cluster.local", "http://moot-door.ns.svc.example.org",
		"https://user:pass@moot-door.ns.svc", "file:///etc/passwd", "ftp://moot-door.ns.svc", "::", "moot-door",
	} {
		if got := inClusterDoor(address, "ns", schemeHTTPS); got != "https://moot-door.ns.svc" {
			t.Errorf("%q was followed to %q", address, got)
		}
	}
}

func mootNamed(ns, address string) *kubemootv1alpha1.Moot {
	return &kubemootv1alpha1.Moot{
		ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: mootName},
		Status:     kubemootv1alpha1.MootStatus{DoorAddress: address},
	}
}

func clusterWith(t *testing.T, objs ...client.Object) client.Client {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := kubemootv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	return fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).Build()
}

func TestDoorsReadTheAddressFromTheMootStatus(t *testing.T) {
	deleting := mootNamed("going", "http://moot-door.going.svc.cluster.local")
	now := metav1.Now()
	deleting.DeletionTimestamp, deleting.Finalizers = &now, []string{"x"}
	c := clusterWith(t, mootNamed("ns", plainDoor), mootNamed("fresh", ""), deleting)
	doors := NewDoors(c)
	ctx := context.Background()

	if got, err := doors.Address(ctx, "ns"); err != nil || got != plainDoor {
		t.Fatalf("%q %v", got, err)
	}
	if got, err := doors.Address(ctx, "plain"); err != nil || got != "" {
		t.Fatalf("a namespace with no Moot: %q %v", got, err)
	}
	if got, err := doors.Address(ctx, "going"); err != nil || got != "" {
		t.Fatalf("a Moot being deleted counts as none: %q %v", got, err)
	}
	if _, err := doors.Address(ctx, "fresh"); !errors.Is(err, ErrDoorStarting) {
		t.Fatalf("a Moot with no door address yet: %v", err)
	}
}

func TestDoorsListEveryLiveMoot(t *testing.T) {
	deleting := mootNamed("going", plainDoor)
	now := metav1.Now()
	deleting.DeletionTimestamp, deleting.Finalizers = &now, []string{"x"}
	doors := NewDoors(clusterWith(t, mootNamed("ns", plainDoor), mootNamed("fresh", ""), deleting))
	ctx := context.Background()
	all, err := doors.Moots(ctx)
	if err != nil || len(all) != 2 || all["fresh"] != "" || all["ns"] == "" {
		t.Fatalf("%v %v", all, err)
	}
	if _, err := NewDoors(failingReader{}).Moots(ctx); err == nil {
		t.Fatal("a failing list is an error")
	}
}

func TestListerShowsMootCrewsFromTheDoorAndOtherCrewsFromTheirResources(t *testing.T) {
	door := newFakeMootDoor()
	defer door.srv.Close()
	// The Moot namespace holds a Crew resource the door does not list: the door decides there.
	c := clusterWith(t,
		mootNamed("m", door.srv.URL),
		crew("hidden", "m", nil, true),
		crew(pilotName, "plain", &kubemootv1alpha1.DiscussionConfig{Enabled: ptr.To(true)}, true),
	)
	doors := NewDoors(c)
	listing, err := NewLister(c, doors, doorGateway(doors)).List(context.Background(), "")
	if err != nil || len(listing.Unavailable) != 0 {
		t.Fatalf("%+v %v", listing, err)
	}
	got := map[string]Crew{}
	for _, cr := range listing.Crews {
		got[cr.Namespace+"/"+cr.Name] = cr
	}
	if len(got) != 3 || got["m/alpha"].Moot != mootName || got["m/alpha"].Description != "the first" ||
		got["plain/pilot"].Moot != "" || !got["plain/pilot"].Ready {
		t.Fatalf("%+v", got)
	}
	if _, ok := got["m/hidden"]; ok {
		t.Fatal("a crew the door did not list was listed from its resource")
	}
}

func TestAMootWhoseDoorCannotBeAskedIsReportedNotHidden(t *testing.T) {
	c := clusterWith(t, mootNamed("down", "http://127.0.0.1:1"), mootNamed("fresh", ""),
		crew(pilotName, "plain", nil, true))
	doors := NewDoors(c)
	listing, err := NewLister(c, doors, doorGateway(doors)).List(context.Background(), "")
	if err != nil || len(listing.Crews) != 1 || len(listing.Unavailable) != 2 {
		t.Fatalf("%+v %v", listing, err)
	}
	svc := NewService(staticLister{unavailable: listing.Unavailable}, NewGateway(), NewStore(time.Hour), 1)
	res, _, _ := svc.Ask(context.Background(), nil, AskInput{Crew: "x", Question: "q"})
	if res == nil || !res.IsError || !strings.Contains(fmt.Sprint(res.Content[0]), "could not be listed") {
		t.Fatalf("an unknown crew with an unlistable Moot must say so: %+v", res)
	}
	_, out, _ := svc.ListCrews(context.Background(), nil, ListCrewsInput{})
	if len(out.Unavailable) != 2 {
		t.Fatalf("%+v", out)
	}
}

var conversationCrews = staticLister{crews: []Crew{
	{Name: crewAlpha, Namespace: "m", Moot: mootName}, {Name: crewBeta, Namespace: "m", Moot: mootName},
	{Name: pilotName, Namespace: "plain"},
}}

func TestListConversationsReadsAMootOnceAtItsDoor(t *testing.T) {
	door := newFakeMootDoor()
	defer door.srv.Close()
	svc := NewService(conversationCrews, doorGateway(fixedDoors{"m": door.srv.URL}), NewStore(time.Hour), 1)
	in := ListConversationsInput{Namespace: "m", Limit: ptr.To(5)}
	_, out, err := svc.ListConversations(context.Background(), nil, in)
	if err != nil || len(out.Conversations) != 1 || out.Conversations[0].ConversationID != "c1" ||
		strings.Join(out.Conversations[0].Crews, ",") != "alpha,beta" || out.Conversations[0].Namespace != "m" {
		t.Fatalf("%+v %v", out, err)
	}
	calls, _ := door.seen()
	if len(calls) != 1 || calls[0] != "GET /api/v1/conversations?limit=5" {
		t.Fatalf("a Moot is read once, at the door, with the limit: %v", calls)
	}
}

func TestListConversationsOfANamespaceWithNoMootAsksEachCrewsGateway(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/discussions/{crew}", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, `{"conversations":[{"conversationId":"p1","startedAt":"2026-12-01T11:00:00Z",`+
			`"lastTurnAt":"2026-12-01T11:00:00Z","turns":1}]}`)
	})
	perCrew := httptest.NewServer(mux)
	defer perCrew.Close()
	gateway := NewGatewayAt(func(_, crew string) string { return perCrew.URL + "/api/v1/discussions/" + crew })
	svc := NewService(conversationCrews, gateway, NewStore(time.Hour), 1)
	_, out, err := svc.ListConversations(context.Background(), nil, ListConversationsInput{Namespace: "plain"})
	if err != nil || len(out.Conversations) != 1 || out.Conversations[0].ConversationID != "p1" ||
		strings.Join(out.Conversations[0].Crews, ",") != pilotName {
		t.Fatalf("a namespace with no Moot lists each crew's gateway: %+v %v", out, err)
	}
}

func TestListConversationsSortsNewestFirstAndReportsWhatFailed(t *testing.T) {
	door := newFakeMootDoor()
	defer door.srv.Close()
	crews := staticLister{crews: []Crew{{Name: crewAlpha, Namespace: "m", Moot: mootName}, {Name: "x", Namespace: "gone", Moot: mootName}}}
	svc := NewService(crews, doorGateway(fixedDoors{"m": door.srv.URL, "gone": "http://127.0.0.1:1"}), NewStore(time.Hour), 1)
	_, out, err := svc.ListConversations(context.Background(), nil, ListConversationsInput{})
	if err != nil || len(out.Conversations) != 1 || len(out.Unavailable) != 1 || !strings.HasPrefix(out.Unavailable[0], "gone: ") {
		t.Fatalf("%+v %v", out, err)
	}
	if res, _, _ := NewService(staticLister{err: errors.New("boom")}, NewGateway(), NewStore(time.Hour), 1).
		ListConversations(context.Background(), nil, ListConversationsInput{}); res == nil || !res.IsError {
		t.Fatal("a failed listing is a tool error")
	}
}

func TestAccountsKeyAMootCrewByItsMoot(t *testing.T) {
	if got := crewKeyOf(Crew{Name: guideName, Namespace: "ns", Moot: mootName}); got != "ns/moot" {
		t.Fatalf("%q", got)
	}
	if got := crewKeyOf(Crew{Name: guideName, Namespace: "ns"}); got != "ns/guide" {
		t.Fatalf("%q", got)
	}
}

func TestAnAssertionThatCannotBeMadeForTheDoorRefusesTheListing(t *testing.T) {
	signer, _ := hopKeyPair(t)
	ctx := withAsserter(context.Background(), signer, &identity.Identity{Subject: strings.Repeat("x", 4096)})
	door := newFakeMootDoor()
	defer door.srv.Close()
	if _, err := doorGateway(fixedDoors{"ns": door.srv.URL}).MootCrews(ctx, "ns"); err == nil {
		calls, _ := door.seen()
		t.Fatalf("an unassertable person was listed for; the door saw %v", calls)
	}
}

func TestListingOneNamespaceAsksNoOtherDoor(t *testing.T) {
	wanted, other := newFakeMootDoor(), newFakeMootDoor()
	defer wanted.srv.Close()
	defer other.srv.Close()
	c := clusterWith(t, mootNamed("a", wanted.srv.URL), mootNamed("b", other.srv.URL), crew(pilotName, "plain", nil, true))
	doors := NewDoors(c)
	lister := NewLister(c, doors, doorGateway(doors))

	listing, err := lister.List(context.Background(), "a")
	if err != nil || len(listing.Crews) != 2 || listing.Crews[0].Namespace != "a" {
		t.Fatalf("%+v %v", listing, err)
	}
	if calls, _ := other.seen(); len(calls) != 0 {
		t.Fatalf("an ask in one namespace called another namespace's door: %v", calls)
	}
	if listing, _ := lister.List(context.Background(), "plain"); len(listing.Crews) != 1 || listing.Crews[0].Name != pilotName {
		t.Fatalf("a namespace with no Moot: %+v", listing)
	}
	all, err := lister.List(context.Background(), "")
	if err != nil || len(all.Crews) != 5 {
		t.Fatalf("every namespace: %+v %v", all, err)
	}
}

func TestOneDoorThatIsDownDelaysNoOther(t *testing.T) {
	fine := newFakeMootDoor()
	defer fine.srv.Close()
	hang := make(chan struct{})
	stuck := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-hang:
		case <-r.Context().Done():
		}
	}))
	defer stuck.Close()
	defer close(hang)
	c := clusterWith(t, mootNamed("a", fine.srv.URL), mootNamed("b", stuck.URL))
	doors := NewDoors(c)
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	listing, err := NewLister(c, doors, doorGateway(doors)).List(ctx, "")
	if err != nil || len(listing.Crews) != 2 || len(listing.Unavailable) != 1 || !strings.HasPrefix(listing.Unavailable[0], "b: ") {
		t.Fatalf("%+v %v", listing, err)
	}
}
