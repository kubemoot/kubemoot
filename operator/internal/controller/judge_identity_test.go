package controller

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	authenticationv1 "k8s.io/api/authentication/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

const judgeTestToken = "operator-token"

func judgeIdentityFor(t *testing.T, access *kubemootv1alpha1.DiscussionAccess, asked *[]authenticationv1.TokenRequestSpec) *judgeIdentity {
	t.Helper()
	return judgeIdentityFailing(t, access, asked, nil)
}

func judgeIdentityFailing(t *testing.T, access *kubemootv1alpha1.DiscussionAccess, asked *[]authenticationv1.TokenRequestSpec, failWith error) *judgeIdentity {
	t.Helper()
	var mu sync.Mutex
	c := fake.NewClientBuilder().WithScheme(rbacTestClient(t).Scheme()).WithObjects(mootWithAccess(rbacTestNS, access)).
		WithInterceptorFuncs(interceptor.Funcs{SubResourceCreate: func(_ context.Context, _ client.Client, sub string, obj client.Object, body client.Object, _ ...client.SubResourceCreateOption) error {
			req := body.(*authenticationv1.TokenRequest)
			if sub != tokenSubResource || obj.GetName() != "operator" || obj.GetNamespace() != "kubemoot" {
				t.Errorf("token asked for %s %s/%s", sub, obj.GetNamespace(), obj.GetName())
			}
			mu.Lock()
			*asked = append(*asked, req.Spec)
			mu.Unlock()
			if failWith != nil {
				return failWith
			}
			req.Status.Token = judgeTestToken
			return nil
		}}).Build()
	j := newJudgeIdentity(c)
	j.namespace, j.account = "kubemoot", "operator"
	return j
}

func TestJudgeAsksTheDoorWithTheOperatorsOwnToken(t *testing.T) {
	var asked []authenticationv1.TokenRequestSpec
	j := judgeIdentityFor(t, &kubemootv1alpha1.DiscussionAccess{TokenAudiences: []string{identityAudience}}, &asked)

	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { got = r.Header.Get("Authorization") }))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	rt := judgeTransport{next: rewriteHost{to: u.Host}, tokens: j}

	req, _ := http.NewRequest(http.MethodPost, "http://moot-door."+rbacTestNS+".svc:80/api/v1/discussions/judge", strings.NewReader("{}"))
	resp, err := rt.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if got != "Bearer operator-token" {
		t.Errorf("Authorization = %q: the door requires a Kubernetes token and the judge sent none", got)
	}
	if len(asked) != 1 || len(asked[0].Audiences) != 1 || asked[0].Audiences[0] != identityAudience {
		t.Errorf("token asked for with %+v, want the door's audience %q", asked, identityAudience)
	}
	// A second call reuses the token: the operator's API server is not asked per request.
	req2, _ := http.NewRequest(http.MethodGet, "http://moot-door."+rbacTestNS+".svc:80/x", nil)
	if resp, err = rt.RoundTrip(req2); err == nil {
		_ = resp.Body.Close()
	}
	if len(asked) != 1 {
		t.Errorf("token asked for %d times, want it kept while it lives", len(asked))
	}
}

func TestJudgeTokenIsRenewedBeforeItExpires(t *testing.T) {
	var asked []authenticationv1.TokenRequestSpec
	j := judgeIdentityFor(t, nil, &asked)
	now := time.Now()
	j.now = func() time.Time { return now }
	for i := 0; i < 2; i++ {
		if _, err := j.tokenFor(context.Background(), rbacTestNS); err != nil {
			t.Fatal(err)
		}
		now = now.Add(time.Duration(judgeTokenSeconds) * time.Second)
	}
	if len(asked) != 2 || len(asked[0].Audiences) != 0 {
		t.Errorf("asked = %+v, want a fresh token after its life and the API server's audience when none is declared", asked)
	}
}

func TestJudgeSendsNoTokenWhereNoneIsVerified(t *testing.T) {
	var asked []authenticationv1.TokenRequestSpec
	off := false
	j := judgeIdentityFor(t, &kubemootv1alpha1.DiscussionAccess{TokenReview: &off}, &asked)
	if tok, err := j.tokenFor(context.Background(), rbacTestNS); tok != "" || err != nil || len(asked) != 0 {
		t.Errorf("token %q, err %v, asked %d: a Moot that verifies no token is asked as before", tok, err, len(asked))
	}
	if _, ok := doorNamespaceOf("example.com"); ok {
		t.Error("a host that is not a door Service is not given the operator's token")
	}
}

// rewriteHost sends every request to the test server whatever its host.
type rewriteHost struct{ to string }

func (r rewriteHost) RoundTrip(req *http.Request) (*http.Response, error) {
	c := req.Clone(req.Context())
	c.URL.Host = r.to
	return http.DefaultTransport.RoundTrip(c)
}

func TestJudgeTokenKeyIsNamespaceAndAudience(t *testing.T) {
	var asked []authenticationv1.TokenRequestSpec
	j := judgeIdentityFor(t, &kubemootv1alpha1.DiscussionAccess{TokenAudiences: []string{identityAudience}}, &asked)
	j.cached[tokenKey{rbacTestNS, "old-audience"}] = cachedToken{token: "other-audience-token", renewAt: j.now().Add(time.Hour)}
	tok, err := j.tokenFor(context.Background(), rbacTestNS)
	if err != nil || tok != judgeTestToken || len(asked) != 1 {
		t.Errorf("token %q err %v asked %d: a token for another audience must not be reused", tok, err, len(asked))
	}
}

func TestJudgeTokenRequestsRunTogetherWithoutRacing(t *testing.T) {
	var asked []authenticationv1.TokenRequestSpec
	j := judgeIdentityFor(t, nil, &asked)
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if tok, err := j.tokenFor(context.Background(), rbacTestNS); err != nil || tok != judgeTestToken {
				t.Errorf("token %q err %v", tok, err)
			}
		}()
	}
	wg.Wait()
}

func TestJudgeTokenRequestFailureReachesTheUnjudgedReason(t *testing.T) {
	var asked []authenticationv1.TokenRequestSpec
	j := judgeIdentityFailing(t, nil, &asked, errors.New("serviceaccounts \"operator\" is forbidden"))
	p := newTestJudgePass(fakeStore{objs: map[string][]byte{}})
	p.hc = &http.Client{Transport: judgeTransport{next: http.DefaultTransport, tokens: j}}
	ep := "http://moot-door." + rbacTestNS + ".svc:80/api/v1/discussions/judge"
	for attempt := 1; attempt <= maxJudgeAttempts; attempt++ {
		judgeOnce(t, p, ep)
	}
	reason := p.cache.Unjudged[scenarioB]
	for _, want := range []string{"could not get a token for the judge crew's door", "is forbidden"} {
		if !strings.Contains(reason, want) {
			t.Errorf("unjudged reason %q lacks %q", reason, want)
		}
	}
}

func TestJudgeWithoutAnOperatorIdentityNamesIt(t *testing.T) {
	var asked []authenticationv1.TokenRequestSpec
	j := judgeIdentityFor(t, nil, &asked)
	j.namespace = ""
	if _, err := j.tokenFor(context.Background(), rbacTestNS); !errors.Is(err, errNoOperatorIdentity) {
		t.Errorf("err = %v", err)
	}
}
