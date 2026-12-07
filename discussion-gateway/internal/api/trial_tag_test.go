package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kubemoot/kubemoot/operator/pkg/bus"
	"github.com/kubemoot/kubemoot/operator/pkg/identity"
	authenticationv1 "k8s.io/api/authentication/v1"
	authorizationv1 "k8s.io/api/authorization/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

// trialUsers maps the bearer tokens of a namespace to the Kubernetes users they stand for.
var trialUsers = map[string]string{
	runnerToken:     runnerUser,
	"other-sa":      "system:serviceaccount:ns:someone-else",
	"foreign-token": "system:serviceaccount:other-ns:fitness-runner",
	"person-token":  "alice@example.org",
}

// trialCluster knows the tokens in trialUsers and lets every one of them use the crew, so only the
// gateway's own rule decides who may tag a trial.
func trialCluster() *fake.Clientset {
	c := fake.NewSimpleClientset()
	c.PrependReactor("create", "tokenreviews", func(a k8stesting.Action) (bool, runtime.Object, error) {
		tr := a.(k8stesting.CreateAction).GetObject().(*authenticationv1.TokenReview)
		user, ok := trialUsers[tr.Spec.Token]
		return true, &authenticationv1.TokenReview{Status: authenticationv1.TokenReviewStatus{
			Authenticated: ok, User: authenticationv1.UserInfo{Username: user}, Audiences: []string{runnerAudience}}}, nil
	})
	c.PrependReactor("create", "subjectaccessreviews", func(a k8stesting.Action) (bool, runtime.Object, error) {
		return true, &authorizationv1.SubjectAccessReview{Status: authorizationv1.SubjectAccessReviewStatus{Allowed: true}}, nil
	})
	return c
}

// askWithTrial sends a question carrying a trial tag as the holder of token and returns the principal
// the coordinator will read, and the status.
func askWithTrial(t *testing.T, token, body string) (*bus.Principal, int) {
	t.Helper()
	nc, js := jetStreamServer(t)
	createConversationsBucket(t, js)
	rv := identity.Reviewer{Client: trialCluster(), Audiences: []string{runnerAudience}}
	auth := identity.NewAuthenticator(identity.Hasher{}, false, identity.TokenReviewVerifier{Reviewer: rv})
	mux := http.NewServeMux()
	NewHandler(nc, "ns").WithAccess(auth, rv).RegisterRoutes(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	status := do(t, http.MethodPost, srv.URL+postPath, token, body).StatusCode
	if status != http.StatusOK {
		return nil, status
	}
	return queued(t, js).Principal, status
}

func TestTheFitnessRunnersTrialTagIsStampedOnThePrincipal(t *testing.T) {
	p, status := askWithTrial(t, runnerToken, `{"message":"hi","trial":"nightly-1-0"}`)
	if status != http.StatusOK || p == nil || p.Trial != "nightly-1-0" {
		t.Fatalf("status %d, principal %+v: the runner's tag is stamped", status, p)
	}
	p, _ = askWithTrial(t, runnerToken, `{"message":"hi"}`)
	if p == nil || p.Trial != "" {
		t.Fatalf("a runner question with no tag carries none: %+v", p)
	}
}

// A normal caller cannot move a turn into a trial scope: its tag is ignored and the question is
// asked as any other. The same for the runner of another namespace and for a malformed tag.
func TestAForgedTrialTagIsIgnored(t *testing.T) {
	for name, c := range map[string]struct{ token, body string }{
		"another workload":            {"other-sa", `{"message":"hi","trial":"nightly-1-0"}`},
		"a person":                    {"person-token", `{"message":"hi","trial":"nightly-1-0"}`},
		"the runner of another space": {"foreign-token", `{"message":"hi","trial":"nightly-1-0"}`},
		"a tag in the principal":      {"other-sa", `{"message":"hi","principal":{"kind":"kubernetes","trial":"nightly-1-0"}}`},
		"a malformed tag":             {runnerToken, `{"message":"hi","trial":"Not A Name"}`},
		"a tag too long":              {runnerToken, `{"message":"hi","trial":"` + strings.Repeat("a", 300) + `"}`},
	} {
		p, status := askWithTrial(t, c.token, c.body)
		if status != http.StatusOK {
			t.Errorf("%s: status %d, the question is asked as any other", name, status)
			continue
		}
		if p == nil || p.Trial != "" {
			t.Errorf("%s: the tag reached the principal: %+v", name, p)
		}
	}
}

func TestAnAnonymousCallerCannotTagATrial(t *testing.T) {
	nc, js := jetStreamServer(t)
	createConversationsBucket(t, js)
	srv := gatewayServer(t, nc)
	resp := do(t, http.MethodPost, srv.URL+postPath, "", `{"message":"hi","trial":"nightly-1-0"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
	if p := queued(t, js).Principal; p != nil && p.Trial != "" {
		t.Fatalf("a gateway that verifies no one has no runner to believe: %+v", p)
	}
}
