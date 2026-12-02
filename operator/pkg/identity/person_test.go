package identity

import (
	"errors"
	"strings"
	"testing"
	"time"

	josejwt "github.com/go-jose/go-jose/v4/jwt"
)

const (
	testNS   = "team-a"
	testConv = "conv-1"
	testWho  = "abc123"
)

var testNow = time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

func personPair(t *testing.T) (*PersonSigner, *PersonVerifier, string) {
	s, v, priv, _ := personPairKeys(t)
	return s, v, priv
}

func personPairKeys(t *testing.T) (*PersonSigner, *PersonVerifier, string, string) {
	t.Helper()
	priv, pub, err := PersonKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	clock := func() time.Time { return testNow }
	s, err := NewPersonSigner(priv, testNS, clock)
	if err != nil {
		t.Fatal(err)
	}
	v, err := NewPersonVerifier([]string{pub}, testNS, clock)
	if err != nil {
		t.Fatal(err)
	}
	return s, v, priv, pub
}

func TestPersonAssertionRoundTrip(t *testing.T) {
	s, v, _ := personPair(t)
	tok, err := s.Assert(testWho, testConv, testNow.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	got, err := v.Verify(tok)
	if err != nil {
		t.Fatal(err)
	}
	if got != (PersonClaims{Principal: testWho, ConversationID: testConv, Namespace: testNS}) {
		t.Fatalf("claims %+v", got)
	}
}

func TestPersonAssertionRefusals(t *testing.T) {
	s, v, _, pub := personPairKeys(t)
	tok, _ := s.Assert(testWho, testConv, testNow.Add(time.Minute))
	_, otherPub, _ := PersonKeyPair()
	otherKey, _ := NewPersonVerifier([]string{otherPub}, testNS, func() time.Time { return testNow })
	otherNS, _ := NewPersonVerifier([]string{pub}, "team-b", func() time.Time { return testNow })
	late := *v
	late.now = func() time.Time { return testNow.Add(time.Minute + personSkew + time.Second) }
	early := *v
	early.now = func() time.Time { return testNow.Add(-time.Minute) }
	parts := strings.Split(tok, ".")
	cases := map[string]struct {
		v     *PersonVerifier
		token string
	}{
		"another key":                 {otherKey, tok},
		"a Moot of another namespace": {otherNS, tok},
		"past its lifetime":           {&late, tok},
		"not yet issued":              {&early, tok},
		"tampered payload":            {v, parts[0] + "." + parts[1] + "x." + parts[2]},
		"not a token":                 {v, "not-a-token"},
		"empty":                       {v, ""},
		"hop assertion type":          {v, hopLookalike(t)},
	}
	for name, c := range cases {
		if _, err := c.v.Verify(c.token); !errors.Is(err, ErrPersonAssertion) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func hopLookalike(t *testing.T) string {
	t.Helper()
	key := hopKey(t)
	signer, err := NewHopSigner(key, "kubemoot-hop/x", func() time.Time { return testNow })
	if err != nil {
		t.Fatal(err)
	}
	tok, err := signer.Assert("kubemoot-moot-store", testWho, nil)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

func TestPersonAssertionNeedsAPersonAndAConversation(t *testing.T) {
	s, _, _ := personPair(t)
	for _, c := range [][2]string{{"", testConv}, {testWho, ""}} {
		if _, err := s.Assert(c[0], c[1], testNow.Add(time.Minute)); err == nil {
			t.Errorf("%v must be refused", c)
		}
	}
}

func TestPersonKeyHelpers(t *testing.T) {
	priv, pub, err := PersonKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	if got, err := PublicKeyOf(priv); err != nil || got != pub {
		t.Fatalf("the public half is derived from the private: %v", err)
	}
	if _, err := PublicKeyOf("nope"); err == nil {
		t.Fatal("not PEM must fail")
	}
	if got := SplitPEMs(pub + "\n" + pub); len(got) != 2 {
		t.Fatalf("two blocks, got %d", len(got))
	}
	if _, err := NewPersonSigner(priv, "", nil); err == nil {
		t.Fatal("a signer needs a namespace")
	}
	if _, err := NewPersonVerifier(nil, testNS, nil); err == nil {
		t.Fatal("a verifier needs a key")
	}
	if _, err := NewPersonVerifier([]string{"nope"}, testNS, nil); err == nil {
		t.Fatal("a verifier needs a key that parses")
	}
}

func at(base time.Time, d time.Duration) func() time.Time {
	return func() time.Time { return base.Add(d) }
}

func TestPersonAssertionLastsUntilTheTurnsDeadline(t *testing.T) {
	s, v, _ := personPair(t)
	deadline := testNow.Add(PersonAssertionMaxLifetime)
	tok, err := s.Assert(testWho, testConv, deadline)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []time.Duration{10 * time.Minute, 29 * time.Minute} {
		later := *v
		later.now = at(testNow, d)
		if got, err := later.Verify(tok); err != nil || got.Principal != testWho || got.ConversationID != testConv {
			t.Errorf("a turn %v long must still write person memory: %v", d, err)
		}
	}
	expired := *v
	expired.now = at(testNow, PersonAssertionMaxLifetime+personSkew)
	if _, err := expired.Verify(tok); !errors.Is(err, ErrPersonAssertion) {
		t.Errorf("an assertion past the turn's deadline must be refused: %v", err)
	}
}

func TestPersonAssertionDeadlineIsBoundedAndInTheFuture(t *testing.T) {
	s, v, _ := personPair(t)
	if _, err := s.Assert(testWho, testConv, testNow); err == nil {
		t.Error("a deadline that is not in the future must be refused")
	}
	tok, err := s.Assert(testWho, testConv, testNow.Add(24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	capped := *v
	capped.now = at(testNow, PersonAssertionMaxLifetime+personSkew+time.Second)
	if _, err := capped.Verify(tok); !errors.Is(err, ErrPersonAssertion) {
		t.Errorf("a long deadline is capped at the maximum lifetime: %v", err)
	}
}

func TestVerifierRefusesALifetimeAboveTheCap(t *testing.T) {
	s, v, _ := personPair(t)
	long := forgeLong(t, s, testNow.Add(PersonAssertionMaxLifetime+time.Minute))
	if _, err := v.Verify(long); !errors.Is(err, ErrPersonAssertion) {
		t.Errorf("a lifetime above the cap must be refused: %v", err)
	}
	ok := forgeLong(t, s, testNow.Add(PersonAssertionMaxLifetime))
	if _, err := v.Verify(ok); err != nil {
		t.Errorf("a lifetime at the cap is accepted: %v", err)
	}
}

// forgeLong signs an assertion directly, bypassing the signer's cap, as a holder of the key could.
func forgeLong(t *testing.T, s *PersonSigner, expiry time.Time) string {
	t.Helper()
	tok, err := josejwt.Signed(s.signer).Claims(personClaims{
		Claims: josejwt.Claims{
			Issuer: "x", Subject: testWho, ID: "id", Audience: josejwt.Audience{PersonAssertionAudience},
			IssuedAt: josejwt.NewNumericDate(testNow), Expiry: josejwt.NewNumericDate(expiry),
		},
		ConversationID: testConv, Namespace: testNS,
	}).Serialize()
	if err != nil {
		t.Fatal(err)
	}
	return tok
}
