package controller

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

const (
	// revisionFixture and its digest are the bytes the gateway's tests hash too: both sides must agree.
	revisionFixture       = `{"callers":{"system:serviceaccount:crew-a:agent-one":[]}}`
	revisionFixtureDigest = "1aaab4ac32dea78c048824efa7a8e51c8c87cc5cbe604f76a3d3bd4c67ad56b3"
)

// revisionTransport answers the revision route with status and body, and every other request with 500.
func revisionTransport(status int, body string) roundTripFunc {
	return func(req *http.Request) (*http.Response, error) {
		code, answer := http.StatusInternalServerError, ""
		if req.URL.Path == callersRevisionPath && req.Header.Get("Authorization") != "" {
			code, answer = status, body
		}
		return &http.Response{StatusCode: code, Status: http.StatusText(code), Header: http.Header{},
			Body: io.NopCloser(strings.NewReader(answer))}, nil
	}
}

func heldRevision(revision string) roundTripFunc {
	return revisionTransport(http.StatusOK, `{"revision":"`+revision+`"}`)
}

// readyStatusOf reports the status of a gateway whose one replica is ready, with want written.
func readyStatusOf(t *testing.T, rt http.RoundTripper, want string) kubemootv1alpha1.MCPGatewayStatus {
	t.Helper()
	gw := adminTestGW()
	token := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: adminTestSecret, Namespace: adminTestNS},
		Data:       map[string][]byte{gatewayAdminTokenKey: []byte("tok-123")},
	}
	cl := fake.NewClientBuilder().WithScheme(gatewayScheme(t)).WithObjects(gw, token).WithStatusSubresource(gw).Build()
	r := &MCPGatewayReconciler{Client: cl, Scheme: gatewayScheme(t), ConfigCache: NewConfigCache(),
		HTTPClient: &http.Client{Transport: rt}}
	deployment := &appsv1.Deployment{Status: appsv1.DeploymentStatus{Replicas: 1, ReadyReplicas: 1}}
	result, err := r.updateStatusFromDeployment(context.Background(), gw, deployment, nil, want)
	if err != nil {
		t.Fatal(err)
	}
	if result.RequeueAfter <= 0 {
		t.Errorf("no requeue: %+v", result)
	}
	return gw.Status
}

func TestCallerListRevisionMatchesTheGatewaysDigest(t *testing.T) {
	if got := callerListRevision([]byte(revisionFixture)); got != revisionFixtureDigest {
		t.Errorf("revision = %s, want %s", got, revisionFixtureDigest)
	}
}

func TestAGatewayIsReadyOnceItHoldsTheWrittenList(t *testing.T) {
	status := readyStatusOf(t, heldRevision(revisionFixtureDigest), revisionFixtureDigest)
	if !status.Ready || status.Phase != phaseReady {
		t.Errorf("status = %+v", status)
	}
}

func TestAGatewayIsNotReadyUntilItHoldsTheWrittenList(t *testing.T) {
	unreachable := roundTripFunc(func(*http.Request) (*http.Response, error) { return nil, errors.New("refused") })
	for name, rt := range map[string]http.RoundTripper{
		"an older list":     heldRevision("0000"),
		"no list":           heldRevision("none"),
		"an error answer":   revisionTransport(http.StatusUnauthorized, ""),
		"an unreadable one": revisionTransport(http.StatusOK, "not json"),
		"no answer":         unreachable,
	} {
		status := readyStatusOf(t, rt, revisionFixtureDigest)
		if status.Ready || status.Phase != phaseDeploying || status.Message != messageCallersNotLoaded {
			t.Errorf("%s: status = %+v", name, status)
		}
	}
}

// A list the operator could not write has no revision, which no gateway holds.
func TestAGatewayIsNotReadyWhenTheListWasNotWritten(t *testing.T) {
	if status := readyStatusOf(t, heldRevision("none"), ""); status.Ready {
		t.Errorf("status = %+v", status)
	}
}

func TestAGatewayImageWithoutTheRevisionRouteIsReady(t *testing.T) {
	status := readyStatusOf(t, revisionTransport(http.StatusNotFound, ""), revisionFixtureDigest)
	if !status.Ready {
		t.Errorf("status = %+v", status)
	}
}

func TestAGatewayThatReadsNoListNeedsNoRevision(t *testing.T) {
	gw := adminTestGW()
	gw.Spec.Implementation = kubemootv1alpha1.ImplementationContextForge
	if !adminTestReconciler(t, nil).callersLoaded(context.Background(), gw, "") {
		t.Error("a gateway without a callers list was held back")
	}
}
