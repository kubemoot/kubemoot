package workload_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kubemoot/kubemoot/moot-store/internal/workload"
	"github.com/kubemoot/kubemoot/operator/pkg/identity"
)

const registry = `{"callers":[
  {"namespace":"m","serviceAccount":"agent-pilot","component":"agent-runtime","crew":"pilot"},
  {"namespace":"m","serviceAccount":"gateway","component":"gateway"},
  {"namespace":"ko","serviceAccount":"operator","component":"operator"}]}`

func TestRegistryParses(t *testing.T) {
	reg, err := workload.ParseRegistry(strings.NewReader(registry))
	if err != nil {
		t.Fatal(err)
	}
	w, ok := reg.Lookup(workload.UserName("m", "agent-pilot"))
	if !ok || w.Component != workload.AgentRuntime || w.Crew != "pilot" || w.Namespace != "m" {
		t.Fatalf("lookup: %+v %v", w, ok)
	}
	if _, ok := reg.Lookup(workload.UserName("other", "agent-pilot")); ok {
		t.Fatal("the namespace is part of the identity: a ServiceAccount of the same name elsewhere is a stranger")
	}
}

func TestRegistryRefusesBadEntries(t *testing.T) {
	for name, doc := range map[string]string{
		"malformed":              `{`,
		"unknown field":          `{"callers":[],"extra":1}`,
		"no namespace":           `{"callers":[{"serviceAccount":"a","component":"gateway"}]}`,
		"unknown component":      `{"callers":[{"namespace":"m","serviceAccount":"a","component":"root"}]}`,
		"agent without a crew":   `{"callers":[{"namespace":"m","serviceAccount":"a","component":"agent-runtime"}]}`,
		"gateway with a crew":    `{"callers":[{"namespace":"m","serviceAccount":"a","component":"gateway","crew":"pilot"}]}`,
		"crew not a name":        `{"callers":[{"namespace":"m","serviceAccount":"a","component":"agent-runtime","crew":"Not A Crew"}]}`,
		"the same account twice": `{"callers":[{"namespace":"m","serviceAccount":"a","component":"gateway"},{"namespace":"m","serviceAccount":"a","component":"operator"}]}`,
	} {
		if _, err := workload.ParseRegistry(strings.NewReader(doc)); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
	if _, err := workload.LoadRegistry("/nonexistent/callers.json"); err == nil {
		t.Error("a missing file is an error")
	}
}

type fakeReviewer struct {
	id  *identity.Identity
	err error
}

func (f fakeReviewer) Review(_ context.Context, _ string) (*identity.Identity, error) {
	return f.id, f.err
}

func TestTokenReviewVerifier(t *testing.T) {
	reg, err := workload.ParseRegistry(strings.NewReader(registry))
	if err != nil {
		t.Fatal(err)
	}
	sa := func(ns, name string) *identity.Identity {
		return &identity.Identity{Issuer: identity.IssuerKubernetes, Subject: workload.UserName(ns, name)}
	}
	cases := []struct {
		name string
		rev  fakeReviewer
		want error
		crew string
	}{
		{"registered agent", fakeReviewer{id: sa("m", "agent-pilot")}, nil, "pilot"},
		{"registered gateway", fakeReviewer{id: sa("m", "gateway")}, nil, ""},
		{"no credential", fakeReviewer{err: identity.ErrNoCredential}, workload.ErrUnauthenticated, ""},
		{"invalid token", fakeReviewer{err: identity.ErrInvalid}, workload.ErrUnauthenticated, ""},
		{"a person's token", fakeReviewer{id: &identity.Identity{Issuer: "oidc", Subject: "alice"}},
			workload.ErrUnauthenticated, ""},
		{"a user that is not a ServiceAccount", fakeReviewer{id: &identity.Identity{Issuer: identity.IssuerKubernetes,
			Subject: "admin"}}, workload.ErrUnauthenticated, ""},
		{"valid but unregistered", fakeReviewer{id: sa("m", "intruder")}, workload.ErrUnknownWorkload, ""},
		{"the API server is down", fakeReviewer{err: errors.New("connection refused")}, workload.ErrVerifierUnavailable,
			""},
	}
	for _, c := range cases {
		v := workload.TokenReviewVerifier{Reviewer: c.rev, Registry: reg}
		w, err := v.Verify(httptest.NewRequest(http.MethodGet, "/", nil))
		if !errors.Is(err, c.want) && (c.want != nil || err != nil) {
			t.Errorf("%s: got %v, want %v", c.name, err, c.want)
		}
		if c.want == nil && w.Crew != c.crew {
			t.Errorf("%s: crew %q, want %q", c.name, w.Crew, c.crew)
		}
	}
}

func TestStaticVerifier(t *testing.T) {
	v := workload.StaticVerifier{"t": {Component: workload.Gateway}}
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	if _, err := v.Verify(r); !errors.Is(err, workload.ErrUnauthenticated) {
		t.Fatalf("no token: %v", err)
	}
	r.Header.Set("Authorization", "Bearer t")
	if w, err := v.Verify(r); err != nil || w.Component != workload.Gateway {
		t.Fatalf("known token: %+v %v", w, err)
	}
}
