package liaison

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/pkg/identity"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

const (
	trustingNS    = "trusting"
	plainNS       = "plain"
	otherKeyNS    = "otherkey"
	liaisonHop    = "liaison"
	trustedCrew   = "c"
	oneCrewPrefix = "Bearer "
	publicKeyPEM  = "PUBLIC KEY"
)

func newKey(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func publicPEMOf(t *testing.T, key *ecdsa.PrivateKey) string {
	t.Helper()
	der, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: publicKeyPEM, Bytes: der}))
}

func moot(name, ns string, hops ...kubemootv1alpha1.TrustedHop) *kubemootv1alpha1.Moot {
	m := &kubemootv1alpha1.Moot{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Status:     kubemootv1alpha1.MootStatus{Namespace: ns},
	}
	if hops != nil {
		m.Spec.Door = &kubemootv1alpha1.MootDoor{Access: &kubemootv1alpha1.DiscussionAccess{TrustedHops: hops}}
	}
	return m
}

func hopTrustFixture(t *testing.T, key *ecdsa.PrivateKey, moots ...*kubemootv1alpha1.Moot) (client.Client, HopTrust, *identity.HopSigner) {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := kubemootv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	b := fake.NewClientBuilder().WithScheme(scheme)
	for _, m := range moots {
		b = b.WithObjects(m)
	}
	c := b.Build()
	signer, err := identity.NewHopSigner(key, liaisonHop, nil)
	if err != nil {
		t.Fatal(err)
	}
	return c, NewHopTrust(c, signer), signer
}

func TestHopTrustMatchesTheHopByNameAndSigningKey(t *testing.T) {
	key, other := newKey(t), newKey(t)
	_, trust, _ := hopTrustFixture(t, key,
		moot("a", trustingNS, kubemootv1alpha1.TrustedHop{Name: liaisonHop, PublicKeys: []string{publicPEMOf(t, other), publicPEMOf(t, key)}}),
		moot("b", plainNS),
		moot("c", otherKeyNS, kubemootv1alpha1.TrustedHop{Name: liaisonHop, PublicKeys: []string{publicPEMOf(t, other)}}),
		moot("d", "otherhop", kubemootv1alpha1.TrustedHop{Name: "someone", PublicKeys: []string{publicPEMOf(t, key)}}),
	)
	for ns, want := range map[string]bool{trustingNS: true, plainNS: false, otherKeyNS: false, "otherhop": false, "nomoot": false} {
		got, err := trust.Trusts(context.Background(), ns)
		if err != nil || got != want {
			t.Errorf("%s: trusts = %v, %v; want %v", ns, got, err, want)
		}
	}
}

// TestAMixOfCrewsGetsAssertionsAndTokens is one fan-out: the same person is asserted to the
// crew that lists the liaison and keeps their token for the crew that does not.
func TestAMixOfCrewsGetsAssertionsAndTokens(t *testing.T) {
	key := newKey(t)
	_, trust, signer := hopTrustFixture(t, key,
		moot("a", trustingNS, kubemootv1alpha1.TrustedHop{Name: liaisonHop, PublicKeys: []string{publicPEMOf(t, key)}}),
		moot("b", plainNS),
	)
	ctx := withCredential(withVerifiedAsserter(context.Background(), signer, trust,
		&identity.Identity{Issuer: upstreamName, Subject: upstreamSubject}), upstreamToken)

	got, err := credentialFor(ctx, plainNS, trustedCrew)
	if err != nil || got != upstreamToken {
		t.Errorf("non-trusting crew: %q, %v; want the person's token", got, err)
	}
	got, err = credentialFor(ctx, trustingNS, trustedCrew)
	if err != nil || got == upstreamToken || strings.Count(got, ".") != 2 {
		t.Fatalf("trusting crew: %q, %v; want an assertion", got, err)
	}
	verifier, err := identity.NewHopVerifier([]identity.TrustedHopConfig{{
		Name: liaisonHop, Audience: identity.HopAudience(trustingNS, trustedCrew), PublicKeys: []string{publicPEMOf(t, key)},
	}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/", nil)
	req.Header.Set("Authorization", oneCrewPrefix+got)
	if id, err := verifier.Verify(req); err != nil || id.Subject != upstreamName+":"+upstreamSubject {
		t.Errorf("assertion: %+v, %v", id, err)
	}
}

// TestACrewWhoseSpecChangesIsFollowedWithNoRestart: each decision reads the Moot, so adding or
// removing the hop changes the very next call.
func TestACrewWhoseSpecChangesIsFollowedWithNoRestart(t *testing.T) {
	key := newKey(t)
	c, trust, signer := hopTrustFixture(t, key, moot("a", trustingNS))
	ctx := withCredential(withVerifiedAsserter(context.Background(), signer, trust,
		&identity.Identity{Issuer: upstreamName, Subject: upstreamSubject}), upstreamToken)
	if got, _ := credentialFor(ctx, trustingNS, trustedCrew); got != upstreamToken {
		t.Fatalf("before the hop is listed: %q", got)
	}
	m := &kubemootv1alpha1.Moot{}
	if err := c.Get(context.Background(), client.ObjectKey{Name: "a"}, m); err != nil {
		t.Fatal(err)
	}
	m.Spec.Door = &kubemootv1alpha1.MootDoor{Access: &kubemootv1alpha1.DiscussionAccess{
		TrustedHops: []kubemootv1alpha1.TrustedHop{{Name: liaisonHop, PublicKeys: []string{publicPEMOf(t, key)}}}}}
	if err := c.Update(context.Background(), m); err != nil {
		t.Fatal(err)
	}
	if got, _ := credentialFor(ctx, trustingNS, trustedCrew); got == upstreamToken || got == "" {
		t.Errorf("after the hop is listed: %q, want an assertion", got)
	}
	m.Spec.Door = nil
	if err := c.Update(context.Background(), m); err != nil {
		t.Fatal(err)
	}
	if got, _ := credentialFor(ctx, trustingNS, trustedCrew); got != upstreamToken {
		t.Errorf("after the hop is removed: %q, want the token", got)
	}
}

// errTrust is a HopTrust that cannot decide.
type errTrust struct{}

func (errTrust) Trusts(context.Context, string) (bool, error) {
	return false, errors.New("moots unreadable")
}

func TestATrustErrorReturnsTheErrorAndNoCredential(t *testing.T) {
	signer, _ := hopKeyPair(t)
	ctx := withCredential(withVerifiedAsserter(context.Background(), signer, errTrust{},
		&identity.Identity{Issuer: upstreamName, Subject: upstreamSubject}), upstreamToken)
	got, err := credentialFor(ctx, trustingNS, trustedCrew)
	if err == nil || got != "" {
		t.Errorf("credential = %q, %v; want an error and no token or assertion", got, err)
	}
}

// TestRotationMatchesTheKeyThatSigns: a Moot that lists only the old key does not trust a liaison
// that now signs with the new one; one that lists both does; the first key of the file signs.
func TestRotationMatchesTheKeyThatSigns(t *testing.T) {
	oldKey, newKey2 := newKey(t), newKey(t)
	hop := func(keys ...*ecdsa.PrivateKey) kubemootv1alpha1.TrustedHop {
		h := kubemootv1alpha1.TrustedHop{Name: liaisonHop}
		for _, k := range keys {
			h.PublicKeys = append(h.PublicKeys, publicPEMOf(t, k))
		}
		return h
	}
	_, trust, signer := hopTrustFixture(t, newKey2,
		moot("a", "onlyold", hop(oldKey)), moot("b", "both", hop(oldKey, newKey2)), moot("c", "onlynew", hop(newKey2)))
	if kid, _ := identity.KeyThumbprint(&newKey2.PublicKey); signer.KeyID() != kid {
		t.Fatalf("the signer's key is %s, not the one given first", signer.KeyID())
	}
	for ns, want := range map[string]bool{"onlyold": false, "both": true, "onlynew": true} {
		if got, err := trust.Trusts(context.Background(), ns); err != nil || got != want {
			t.Errorf("%s: %v, %v; want %v", ns, got, err, want)
		}
	}
}

// TestAnAssertionForOneCrewIsRefusedByAnotherCrewsGateway uses the real verifier.
func TestAnAssertionForOneCrewIsRefusedByAnotherCrewsGateway(t *testing.T) {
	key := newKey(t)
	_, trust, signer := hopTrustFixture(t, key,
		moot("a", trustingNS, kubemootv1alpha1.TrustedHop{Name: liaisonHop, PublicKeys: []string{publicPEMOf(t, key)}}))
	ctx := withVerifiedAsserter(context.Background(), signer, trust, &identity.Identity{Issuer: upstreamName, Subject: upstreamSubject})
	token, err := credentialFor(ctx, trustingNS, "crew-a")
	if err != nil {
		t.Fatal(err)
	}
	check := func(crew string) error {
		v, err := identity.NewHopVerifier([]identity.TrustedHopConfig{{
			Name: liaisonHop, Audience: identity.HopAudience(trustingNS, crew), PublicKeys: []string{publicPEMOf(t, key)},
		}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, "/", nil)
		req.Header.Set("Authorization", oneCrewPrefix+token)
		_, err = v.Verify(req)
		return err
	}
	if err := check("crew-a"); err != nil {
		t.Errorf("crew A refused its own assertion: %v", err)
	}
	if err := check("crew-b"); !errors.Is(err, identity.ErrInvalid) {
		t.Errorf("crew B accepted crew A's assertion: %v", err)
	}
}

func TestDoorAndServicePeopleCannotCollide(t *testing.T) {
	signer, _ := hopKeyPair(t)
	door := withAsserter(context.Background(), signer, &identity.Identity{Subject: "x:y"})
	svc := withVerifiedAsserter(context.Background(), signer, trustAll, &identity.Identity{Issuer: upstreamName, Subject: "y"})
	d := door.Value(asserterKey{}).(asserter).user
	s := svc.Value(asserterKey{}).(asserter).user
	if d == s || !strings.HasPrefix(d, doorPersonPrefix) || strings.HasPrefix(s, doorPersonPrefix) {
		t.Errorf("door %q and service %q names are not apart", d, s)
	}
	if CheckServiceNames(`[{"name":"door","verifyURL":"https://a.example.com/mcp","subjectClaim":"sub"}]`) == nil {
		t.Error("a service named door was accepted")
	}
	if CheckServiceNames(`[{"name":"a:b","verifyURL":"https://a.example.com/mcp","subjectClaim":"sub"}]`) == nil {
		t.Error("a service name with a colon was accepted")
	}
	if err := CheckServiceNames(`[{"name":"oreilly","verifyURL":"https://a.example.com/mcp","subjectClaim":"sub"}]`); err != nil {
		t.Errorf("a plain name was refused: %v", err)
	}
	if err := CheckServiceNames(""); err != nil {
		t.Errorf("no list was refused: %v", err)
	}
}

func TestTwoMootsInOneNamespaceIsAnError(t *testing.T) {
	key := newKey(t)
	hop := kubemootv1alpha1.TrustedHop{Name: liaisonHop, PublicKeys: []string{publicPEMOf(t, key)}}
	_, trust, _ := hopTrustFixture(t, key, moot("a", trustingNS, hop), moot("b", trustingNS, hop))
	if ok, err := trust.Trusts(context.Background(), trustingNS); ok || !errors.Is(err, ErrManyMoots) {
		t.Errorf("trusts = %v, %v; want ErrManyMoots", ok, err)
	}
}

// TestATicketThatCannotGetACredentialFailsBeforeAnythingStarts: no slot is held and no question
// reaches the gateway.
func TestATicketThatCannotGetACredentialFailsBeforeAnythingStarts(t *testing.T) {
	f := newFakeGateway(synthesisEvents()...)
	defer f.srv.Close()
	svc := newTestService(t, f, 1)
	signer, _ := hopKeyPair(t)
	ctx := withVerifiedAsserter(context.Background(), signer, errTrust{}, &identity.Identity{Issuer: upstreamName, Subject: upstreamSubject})
	if _, err := svc.start(ctx, Crew{Name: testCrew, Namespace: testCrew}, testQuestion, ""); err == nil {
		t.Fatal("a ticket started with no credential decision")
	}
	if len(f.asked()) != 0 || len(svc.inflight) != 0 {
		t.Errorf("asked %v, slots held %d", f.asked(), len(svc.inflight))
	}
}
