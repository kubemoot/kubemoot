package signin

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kubemoot/kubemoot/crew-liaison/internal/accounts"
)

// callTool is what a crew's tool does with a lease: one call to the outside service's API with
// the person's token. It returns the status the service answered.
func callTool(t *testing.T, r *connectRig, token string) int {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, r.up.srv.URL+"/api/search", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := r.up.srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

// doorSignIn signs jane in at the door through the issuer and returns the browser and the
// door token the chat app would hold.
func doorSignIn(t *testing.T, r *connectRig) (*browser, string) {
	t.Helper()
	b := newBrowser(t, r.srv.URL)
	clientID := r.register("Test App")
	verifier, challenge := appVerifier()
	back := r.allow(b, r.signIn(b, clientID, challenge, janeClaims))
	resp := r.postToken(url.Values{
		paramGrantType: {grantAuthCode}, paramClientID: {clientID}, paramCode: {back.Query().Get(paramCode)},
		paramCodeVerifier: {verifier}, paramRedirect: {appRedirect}, paramResource: {r.cfg.Resource()},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("door token: %d", resp.StatusCode)
	}
	var tok tokenResponse
	decode(t, resp, &tok)
	return b, tok.AccessToken
}

// connectInBrowser is the person opening the connect link, allowing it, and coming back from
// the service, in the browser that holds their door session.
func connectInBrowser(t *testing.T, r *connectRig, b *browser) {
	t.Helper()
	page := r.openLink(b, r.linkPath(userJane, acctLibrary), janeClaims)
	toService := location(t, r.press(b, body(t, page)))
	done := r.serviceReturn(b, toService, nil)
	if done.StatusCode != http.StatusOK || !strings.Contains(body(t, done), "Connected") {
		t.Fatalf("connect: %d", done.StatusCode)
	}
}

// TestEndToEndDoorSignInConnectLeaseRefreshAndToolCall follows one person through the door: sign
// in at the issuer, connect an outside account, a crew's lease of the token, the refresh once the
// access token is nearly over, a tool call with the refreshed token, and the disconnect.
func TestEndToEndDoorSignInConnectLeaseRefreshAndToolCall(t *testing.T) {
	if testing.Short() {
		t.Skip("long: drives sign-in, connect, lease, refresh and a tool call through every layer of the door")
	}
	r := newConnectRig(t)
	b, doorToken := doorSignIn(t, r)
	assertDoorTokenNamesJane(t, r, doorToken)
	connectInBrowser(t, r, b)

	var offset atomic.Int64
	broker := accounts.NewBroker(r.vault, r.svc.Decls, r.svc.Regs, r.svc.Client, func() time.Time { return time.Now().Add(time.Duration(offset.Load())) })
	person := r.svc.PrincipalID(userJane)
	first := leaseOf(t, broker, person, upstreamAccess)
	if callTool(t, r, first.Token) != http.StatusOK || r.up.refreshCount() != 0 {
		t.Fatal("the tool call with the connected token must succeed and ask for no refresh")
	}

	// The 900 second access token then has half of RenewBefore left, so the lease refreshes it.
	offset.Store(int64(900*time.Second - accounts.RenewBefore/2))
	second := leaseOf(t, broker, person, upstreamAccess+"-1")
	if r.up.refreshCount() != 1 || callTool(t, r, second.Token) != http.StatusOK {
		t.Fatalf("the refreshed token must work after one refresh, got %d", r.up.refreshCount())
	}
	if callTool(t, r, first.Token) != http.StatusUnauthorized {
		t.Fatal("the old access token must no longer work")
	}
	assertOthersHoldNoLease(t, r, broker, person)
	assertDisconnectEnds(t, r, broker, person)
}

func assertDoorTokenNamesJane(t *testing.T, r *connectRig, doorToken string) {
	t.Helper()
	id, err := r.door.Verify(bearerRequest(doorToken))
	if err != nil || id.Subject != userJane {
		t.Fatalf("the door token names %+v, %v", id, err)
	}
	if strings.Contains(doorToken, upstreamAccess) {
		t.Fatal("the chat app's token must not carry the outside service's")
	}
}

// leaseOf leases the account for the guide crew and checks the token and its hosts.
func leaseOf(t *testing.T, broker *accounts.Broker, person, want string) accounts.Lease {
	t.Helper()
	l, err := broker.Lease(context.Background(), person, acctLibrary, libraryCrew)
	if err != nil || l.Token != want || len(l.TokenHosts) != 1 {
		t.Fatalf("lease: %+v %v", l, err)
	}
	return l
}

// assertOthersHoldNoLease checks another crew and another person get no lease of jane's account.
func assertOthersHoldNoLease(t *testing.T, r *connectRig, broker *accounts.Broker, person string) {
	t.Helper()
	ctx := context.Background()
	var lease *accounts.LeaseError
	if _, err := broker.Lease(ctx, person, acctLibrary, "ns/other"); !errors.As(err, &lease) {
		t.Fatalf("another crew must not lease the account: %v", err)
	}
	if _, err := broker.Lease(ctx, r.svc.PrincipalID(otherUser), acctLibrary, libraryCrew); !errors.As(err, &lease) || lease.Reason != accounts.ReasonNoGrant {
		t.Fatalf("another person must hold no lease: %v", err)
	}
}

// assertDisconnectEnds checks that a disconnect revokes at the service and ends the leases.
func assertDisconnectEnds(t *testing.T, r *connectRig, broker *accounts.Broker, person string) {
	t.Helper()
	ctx := context.Background()
	out, err := r.svc.Disconnect(ctx, person, acctLibrary)
	if err != nil || !out.Revoked {
		t.Fatalf("disconnect: %+v %v", out, err)
	}
	var lease *accounts.LeaseError
	if _, err := broker.Lease(ctx, person, acctLibrary, libraryCrew); !errors.As(err, &lease) || lease.Reason != accounts.ReasonNoGrant {
		t.Fatalf("after the disconnect: %v", err)
	}
	r.up.mu.Lock()
	defer r.up.mu.Unlock()
	if len(r.up.revoked) != 1 || r.up.revoked[0] != upstreamRefresh+"-1" {
		t.Fatalf("the service was asked to revoke %v", r.up.revoked)
	}
	for _, leak := range []string{upstreamAccess, upstreamRefresh} {
		if strings.Contains(r.logText(), leak) {
			t.Errorf("%q appears in a log", leak)
		}
	}
}
