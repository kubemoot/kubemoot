package liaison

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/kubemoot/kubemoot/operator/pkg/identity"
)

const (
	upstreamToken   = "oreilly-token"
	upstreamSubject = "u-123"
	aliceName       = "alice"
	upstreamName    = "oreilly"
)

// stubService stands in for a service token verifier that accepted a person's own token: the
// identity package tests the real one.
type stubService struct{}

func (stubService) Verify(r *http.Request) (*identity.Identity, error) {
	if identity.BearerToken(r) == upstreamToken {
		return &identity.Identity{Issuer: upstreamName, Subject: upstreamSubject}, nil
	}
	return nil, identity.ErrNoCredential
}

// serviceAuth is an authenticator that knows the service's people and Kubernetes tokens.
// trustsOnly is a HopTrust that lists the namespaces it names.
type trustsOnly map[string]bool

func (t trustsOnly) Trusts(_ context.Context, ns string) (bool, error) { return t[ns], nil }

// trustAll lists every namespace the tests ask through.
var trustAll = trustsOnly{testCrew: true}

func serviceAuth() *identity.Authenticator {
	return identity.NewAuthenticator(identity.Hasher{Key: []byte("install-hash-key")}, false, stubService{})
}

// askThroughHop asks one question through a liaison built with signer and returns the credentials the
// crew's gateway saw.
func askThroughHop(t *testing.T, signer *identity.HopSigner, trust HopTrust, shared string, auth *identity.Authenticator, presented string) []string {
	t.Helper()
	f := newFakeGateway(synthesisEvents()...)
	t.Cleanup(f.srv.Close)
	svc := newTestService(t, f, 4)
	srv := httptest.NewServer(NewHandlerWithHop(svc, shared, auth, nil, signer, trust))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	session := connectSession(ctx, t, srv.URL+"/mcp", presented)
	var asked AskOutput
	out := callTool(ctx, t, session, "ask", map[string]any{argCrew: testCrew, argQuestion: testQuestion, argWaitSeconds: 0})
	if err := json.Unmarshal([]byte(out), &asked); err != nil || asked.ID == "" {
		t.Fatalf("%v %s", err, out)
	}
	settle(t, svc, asked.ID)
	return f.authorizations()
}

func verify(t *testing.T, v *identity.HopVerifier, authorization string) (*identity.Identity, error) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/", nil)
	req.Header.Set("Authorization", authorization)
	return v.Verify(req)
}

// TestAPersonAServiceVerifiedIsAssertedToTheCrew: with hop keys, a person a service accepted is
// vouched for by the liaison, named by the service, and their own token is not forwarded.
func TestAPersonAServiceVerifiedIsAssertedToTheCrew(t *testing.T) {
	signer, verifier := hopKeyPair(t)
	calls := askThroughHop(t, signer, trustAll, "", serviceAuth(), upstreamToken)
	if len(calls) < 2 {
		t.Fatalf("want the question and the stream, got %v", calls)
	}
	for i, got := range calls {
		if got == "Bearer "+upstreamToken {
			t.Fatalf("call %d forwarded the person's own token", i)
		}
		id, err := verify(t, verifier, got)
		if err != nil || id.Subject != upstreamName+":"+upstreamSubject || len(id.Groups) != 0 {
			t.Fatalf("call %d: assertion = %+v, %v", i, id, err)
		}
		p := identity.PrincipalOf(identity.Hasher{Key: []byte("k")}, id)
		if p.Kind != identity.KindSubscriber || p.Issuer != identity.HopIssuerPrefix+"liaison" || p.ID == "" {
			t.Errorf("call %d: crew principal = %+v", i, p)
		}
	}
}

func TestWithNoHopKeyTheServicePersonsOwnTokenGoesOn(t *testing.T) {
	for _, got := range askThroughHop(t, nil, nil, "", serviceAuth(), upstreamToken) {
		if got != "Bearer "+upstreamToken {
			t.Errorf("credential = %q, want the person's own token", got)
		}
	}
}

func TestAnAnonymousCallerIsNeverAsserted(t *testing.T) {
	signer, _ := hopKeyPair(t)
	for _, got := range askThroughHop(t, signer, trustAll, sharedToken, serviceAuth(), sharedToken) {
		if got != "" {
			t.Errorf("an anonymous caller reached the gateway with %q", got)
		}
	}
}

func TestAKubernetesCallerKeepsTheirOwnToken(t *testing.T) {
	signer, _ := hopKeyPair(t)
	auth := identity.NewAuthenticator(identity.Hasher{Key: []byte("k")}, false, clusterAuthVerifier(), stubService{})
	for _, got := range askThroughHop(t, signer, trustAll, "", auth, tokenAlice) {
		if got != "Bearer "+tokenAlice {
			t.Errorf("credential = %q, want the Kubernetes token", got)
		}
	}
}

func TestOnlyTheDoorsOwnPersonHasAccounts(t *testing.T) {
	signer, _ := hopKeyPair(t)
	id := &identity.Identity{Issuer: upstreamName, Subject: upstreamSubject}
	if _, ok := doorUserOf(withVerifiedAsserter(context.Background(), signer, trustAll, id)); ok {
		t.Error("a service's person was given accounts")
	}
	if _, ok := doorUserOf(withAsserter(context.Background(), signer, &identity.Identity{Subject: janeUser})); !ok {
		t.Error("the door's own person lost accounts")
	}
}

func TestNothingIsAssertedForNoOneOrNoKey(t *testing.T) {
	signer, _ := hopKeyPair(t)
	cases := map[string]context.Context{
		"no identity": withVerifiedAsserter(context.Background(), signer, trustAll, nil),
		"no subject":  withVerifiedAsserter(context.Background(), signer, trustAll, &identity.Identity{Issuer: upstreamName}),
		"no key":      withVerifiedAsserter(context.Background(), nil, trustAll, &identity.Identity{Issuer: upstreamName, Subject: "x"}),
		"no trust":    withVerifiedAsserter(context.Background(), signer, nil, &identity.Identity{Issuer: upstreamName, Subject: "x"}),
		"kubernetes":  withVerifiedAsserter(context.Background(), signer, trustAll, &identity.Identity{Issuer: identity.IssuerKubernetes, Subject: aliceName}),
	}
	for name, ctx := range cases {
		if _, ok := ctx.Value(asserterKey{}).(asserter); ok {
			t.Errorf("%s: an asserter was set", name)
		}
	}
}

// TestACrewThatDoesNotListTheLiaisonKeepsThePersonsToken: O'guide-like crews verify the service's
// token themselves, so they are sent it unchanged.
func TestACrewThatDoesNotListTheLiaisonKeepsThePersonsToken(t *testing.T) {
	signer, _ := hopKeyPair(t)
	for _, got := range askThroughHop(t, signer, trustsOnly{}, "", serviceAuth(), upstreamToken) {
		if got != "Bearer "+upstreamToken {
			t.Errorf("credential = %q, want the person's own token", got)
		}
	}
}
