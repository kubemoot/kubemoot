package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kubemoot/kubemoot/operator/pkg/bus"
	"github.com/kubemoot/kubemoot/operator/pkg/identity"
)

// assertingServer is an enforcing gateway whose door signs person assertions, or does not.
func assertingServer(t *testing.T, signer *identity.PersonSigner) (*httptest.Server, ownedSetup) {
	t.Helper()
	nc, js := jetStreamServer(t)
	createConversationsBucket(t, js)
	rv := identity.Reviewer{Client: cluster()}
	auth := identity.NewAuthenticator(identity.Hasher{}, true, identity.TokenReviewVerifier{Reviewer: rv})
	mux := http.NewServeMux()
	h := NewHandler(nc, "ns").WithAccess(auth, rv)
	if signer != nil {
		h.WithPersonSigner(signer)
	}
	h.RegisterRoutes(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	kv, err := js.KeyValue(context.Background(), ownersBucket)
	if err != nil {
		t.Fatal(err)
	}
	return srv, ownedSetup{srv: srv, js: js, kv: kv}
}

func personKeys(t *testing.T) (*identity.PersonSigner, *identity.PersonVerifier) {
	t.Helper()
	priv, pub, err := identity.PersonKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	signer, err := identity.NewPersonSigner(priv, "ns", nil)
	if err != nil {
		t.Fatal(err)
	}
	verifier, err := identity.NewPersonVerifier([]string{pub}, "ns", nil)
	if err != nil {
		t.Fatal(err)
	}
	return signer, verifier
}

func TestTheDoorSignsWhoTheTurnIsFor(t *testing.T) {
	signer, verifier := personKeys(t)
	srv, o := assertingServer(t, signer)
	if resp := do(t, http.MethodPost, srv.URL+postPath, tokenAlice, `{"message":"hi","conversationId":"c1"}`); resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
	p := queued(t, o.js).Principal
	if p == nil || p.Assertion == "" {
		t.Fatalf("principal %+v: want an assertion", p)
	}
	claims, err := verifier.Verify(p.Assertion)
	if err != nil {
		t.Fatal(err)
	}
	if claims.Principal != p.ID || claims.ConversationID != "c1" || claims.Namespace != "ns" {
		t.Fatalf("the assertion names %+v, the principal is %q", claims, p.ID)
	}
	entry, err := o.kv.Get(context.Background(), bus.ConversationOwnerKey("ns", "c1"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(entry.Value()), p.Assertion) {
		t.Fatalf("the owner record holds the assertion: %s", entry.Value())
	}
}

func TestNoAssertionWithoutASignerOrForAnAnonymousCaller(t *testing.T) {
	srv, o := assertingServer(t, nil)
	if resp := do(t, http.MethodPost, srv.URL+postPath, tokenAlice, `{"message":"hi"}`); resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
	if p := queued(t, o.js).Principal; p == nil || p.Assertion != "" {
		t.Fatalf("a door with no signer asserts nothing: %+v", p)
	}
	signer, _ := personKeys(t)
	srv, o = assertingServer(t, signer)
	if resp := do(t, http.MethodPost, srv.URL+postPath, "", `{"message":"hi"}`); resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
	if p := queued(t, o.js).Principal; p == nil || p.Kind != bus.PrincipalKindAnonymous || p.Assertion != "" {
		t.Fatalf("an anonymous caller is no person: %+v", p)
	}
}

func TestTheAssertionLastsAsLongAsTheTurnMayRun(t *testing.T) {
	if turnDeadline != identity.PersonAssertionMaxLifetime {
		t.Fatalf("the turn deadline %v and the verifier's cap %v must be one value", turnDeadline, identity.PersonAssertionMaxLifetime)
	}
	priv, pub, err := identity.PersonKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	signer, err := identity.NewPersonSigner(priv, "ns", nil)
	if err != nil {
		t.Fatal(err)
	}
	h := &Handler{persons: signer}
	token := h.assertionFor(bus.Principal{ID: "alice", Kind: bus.PrincipalKindKubernetes}, "c1")
	if token == "" {
		t.Fatal("no assertion")
	}
	at := func(d time.Duration) *identity.PersonVerifier {
		v, verr := identity.NewPersonVerifier([]string{pub}, "ns", func() time.Time { return time.Now().Add(d) })
		if verr != nil {
			t.Fatal(verr)
		}
		return v
	}
	for _, d := range []time.Duration{2 * time.Minute, 29 * time.Minute} {
		if _, err := at(d).Verify(token); err != nil {
			t.Errorf("a turn %v long still has its assertion: %v", d, err)
		}
	}
	if _, err := at(turnDeadline + time.Minute).Verify(token); err == nil {
		t.Error("an expired turn's assertion must be refused")
	}
}
