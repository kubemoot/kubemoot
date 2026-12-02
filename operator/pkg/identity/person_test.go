package identity

import (
	"errors"
	"strings"
	"testing"
	"time"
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
	tok, err := s.Assert(testWho, testConv)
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
	tok, _ := s.Assert(testWho, testConv)
	_, otherPub, _ := PersonKeyPair()
	otherKey, _ := NewPersonVerifier([]string{otherPub}, testNS, func() time.Time { return testNow })
	otherNS, _ := NewPersonVerifier([]string{pub}, "team-b", func() time.Time { return testNow })
	late := *v
	late.now = func() time.Time { return testNow.Add(PersonAssertionLifetime + personSkew + time.Second) }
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
		if _, err := s.Assert(c[0], c[1]); err == nil {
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
