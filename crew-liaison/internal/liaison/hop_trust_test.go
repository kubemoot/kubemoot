package liaison

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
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
