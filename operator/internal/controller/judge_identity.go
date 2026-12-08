package controller

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	authenticationv1 "k8s.io/api/authentication/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const (
	// judgeTokenSeconds is how long a token the judge asks for lives; it is reused for half that.
	judgeTokenSeconds = int64(3600)
	// tokenSubResource is the ServiceAccount subresource that issues a token.
	tokenSubResource = "token"
)

// errNoOperatorIdentity is returned when the pod does not say which ServiceAccount it runs as.
var errNoOperatorIdentity = errors.New("the operator's namespace and ServiceAccount are not set (OPERATOR_NAMESPACE, " + envOperatorServiceAccount + ")")

// +kubebuilder:rbac:groups="",resources=serviceaccounts/token,verbs=create

// judgeIdentity makes the operator prove who it is to a Moot's door. The judge acts as itself, the
// operator's ServiceAccount, never as a person: the door authorizes it with its own RBAC on the
// judge crew. The token is a TokenRequest for the audience the Moot's door accepts, and is asked
// for again before it expires.
type judgeIdentity struct {
	c         client.Client
	namespace string // the operator's namespace
	account   string // the operator's ServiceAccount
	now       func() time.Time

	mu     sync.Mutex
	cached map[tokenKey]cachedToken
}

// tokenKey is one token: a namespace's door and the audience it accepts.
type tokenKey struct{ namespace, audience string }

type cachedToken struct {
	token   string
	renewAt time.Time
}

func newJudgeIdentity(c client.Client) *judgeIdentity {
	return &judgeIdentity{
		c: c, now: time.Now, cached: map[tokenKey]cachedToken{},
		namespace: os.Getenv(envOperatorNamespace), account: os.Getenv(envOperatorServiceAccount),
	}
}

// tokenFor is the bearer token for the door of namespace, or "" when its Moot verifies no
// Kubernetes token (the caller then asks as it always did). The API calls run outside the lock, so
// one slow door never holds up another; two callers that miss at once may both ask, and the later
// answer replaces the earlier.
func (j *judgeIdentity) tokenFor(ctx context.Context, namespace string) (string, error) {
	moot, err := mootOf(ctx, j.c, namespace)
	if err != nil || moot == nil {
		return "", err
	}
	id := identityFor(moot)
	if id == nil {
		return "", nil
	}
	key := tokenKey{namespace, id.Audience}
	if token, ok := j.cachedToken(key); ok {
		return token, nil
	}
	token, err := j.request(ctx, id.Audience)
	if err != nil {
		return "", err
	}
	j.mu.Lock()
	j.cached[key] = cachedToken{token: token, renewAt: j.now().Add(time.Duration(judgeTokenSeconds/2) * time.Second)}
	j.mu.Unlock()
	return token, nil
}

func (j *judgeIdentity) cachedToken(key tokenKey) (string, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	t, ok := j.cached[key]
	return t.token, ok && j.now().Before(t.renewAt)
}

func (j *judgeIdentity) request(ctx context.Context, audience string) (string, error) {
	if j.namespace == "" || j.account == "" {
		return "", errNoOperatorIdentity
	}
	req := &authenticationv1.TokenRequest{Spec: authenticationv1.TokenRequestSpec{
		ExpirationSeconds: ptr.To(judgeTokenSeconds),
	}}
	if audience != "" {
		req.Spec.Audiences = []string{audience}
	}
	sa := &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: j.account, Namespace: j.namespace}}
	if err := j.c.SubResource(tokenSubResource).Create(ctx, sa, req); err != nil {
		return "", fmt.Errorf("asking for the operator's token: %w", err)
	}
	return req.Status.Token, nil
}

// judgeTransport sends the operator's token to the door a request goes to. A request to a host
// that is not a door Service, or to a Moot that verifies no token, goes as it was.
type judgeTransport struct {
	next   http.RoundTripper
	tokens interface {
		tokenFor(ctx context.Context, namespace string) (string, error)
	}
}

func (t judgeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	ns, ok := doorNamespaceOf(req.URL.Hostname())
	if !ok {
		return t.next.RoundTrip(req)
	}
	token, err := t.tokens.tokenFor(req.Context(), ns)
	if err != nil {
		return nil, fmt.Errorf("could not get a token for the judge crew's door: %w", err)
	}
	if token == "" {
		return t.next.RoundTrip(req)
	}
	authed := req.Clone(req.Context())
	authed.Header.Set("Authorization", "Bearer "+token)
	return t.next.RoundTrip(authed)
}

// doorNamespaceOf is the namespace of a door Service host (moot-door.<namespace>.svc[...]).
func doorNamespaceOf(host string) (string, bool) {
	parts := strings.Split(host, ".")
	if len(parts) < 3 || parts[0] != mootDoorGatewayName || parts[1] == "" || parts[2] != "svc" {
		return "", false
	}
	return parts[1], true
}
