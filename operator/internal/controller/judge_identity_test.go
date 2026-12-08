package controller

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	authenticationv1 "k8s.io/api/authentication/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// operatorJWT is a token naming the operator's ServiceAccount; only the subject is read.
func operatorJWT(sub string) string {
	enc := func(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }
	return enc(`{"alg":"none"}`) + "." + enc(`{"sub":"`+sub+`"}`) + ".sig"
}

func judgeIdentityFor(t *testing.T, access *kubemootv1alpha1.DiscussionAccess, asked *[]authenticationv1.TokenRequestSpec) *judgeIdentity {
	t.Helper()
	file := filepath.Join(t.TempDir(), accountBrokerTokenFile)
	if err := os.WriteFile(file, []byte(operatorJWT("system:serviceaccount:kubemoot:operator")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := fake.NewClientBuilder().WithScheme(rbacTestClient(t).Scheme()).WithObjects(mootWithAccess(rbacTestNS, access)).
		WithInterceptorFuncs(interceptor.Funcs{SubResourceCreate: func(_ context.Context, _ client.Client, sub string, obj client.Object, body client.Object, _ ...client.SubResourceCreateOption) error {
			req := body.(*authenticationv1.TokenRequest)
			if sub != tokenSubResource || obj.GetName() != "operator" || obj.GetNamespace() != "kubemoot" {
				t.Errorf("token asked for %s %s/%s", sub, obj.GetNamespace(), obj.GetName())
			}
			*asked = append(*asked, req.Spec)
			req.Status.Token = "operator-token"
			return nil
		}}).Build()
	j := newJudgeIdentity(c)
	j.ownToken = file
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

func TestSubjectOfRefusesATokenThatIsNotAServiceAccount(t *testing.T) {
	for name, tok := range map[string]string{
		"not a jwt":  "x",
		"bad base64": "a.!!.c",
		"a user":     operatorJWT("alice"),
		"no name":    operatorJWT("system:serviceaccount:ns"),
	} {
		if _, _, err := subjectOf(tok); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if ns, sa, err := subjectOf(operatorJWT("system:serviceaccount:a:b")); err != nil || ns != "a" || sa != "b" {
		t.Errorf("got %q %q %v", ns, sa, err)
	}
}

// rewriteHost sends every request to the test server whatever its host.
type rewriteHost struct{ to string }

func (r rewriteHost) RoundTrip(req *http.Request) (*http.Response, error) {
	c := req.Clone(req.Context())
	c.URL.Host = r.to
	return http.DefaultTransport.RoundTrip(c)
}
