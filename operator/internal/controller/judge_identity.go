package controller

import (
	"context"
	"encoding/base64"
	"encoding/json"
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
	// ownTokenFile is the operator pod's own ServiceAccount token. Only its name claim is read.
	ownTokenFile = "/var/run/secrets/kubernetes.io/serviceaccount/token"
	// judgeTokenSeconds is how long a token the judge asks for lives; it is reused for half that.
	judgeTokenSeconds = int64(3600)
	saSubjectPrefix   = "system:serviceaccount:"
	// tokenSubResource is the ServiceAccount subresource that issues a token.
	tokenSubResource = "token"
)

// judgeIdentity makes the operator prove who it is to a Moot's door. The judge acts as itself, the
// operator's ServiceAccount, never as a person: the door authorizes it with its own RBAC on the
// judge crew. The token is a TokenRequest for the audience the Moot's door accepts, and is asked
// for again before it expires.
type judgeIdentity struct {
	c        client.Client
	ownToken string // file naming the operator's ServiceAccount; "" means ownTokenFile
	now      func() time.Time

	mu     sync.Mutex
	cached map[string]cachedToken // by namespace
}

type cachedToken struct {
	token   string
	renewAt time.Time
}

func newJudgeIdentity(c client.Client) *judgeIdentity {
	return &judgeIdentity{c: c, now: time.Now, cached: map[string]cachedToken{}}
}

// tokenFor is the bearer token for the door of namespace, or "" when its Moot verifies no
// Kubernetes token (the caller then asks as it always did).
func (j *judgeIdentity) tokenFor(ctx context.Context, namespace string) (string, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if t, ok := j.cached[namespace]; ok && j.now().Before(t.renewAt) {
		return t.token, nil
	}
	moot, err := mootOf(ctx, j.c, namespace)
	if err != nil || moot == nil {
		return "", err
	}
	id := identityFor(moot)
	if id == nil {
		return "", nil
	}
	token, err := j.request(ctx, id.Audience)
	if err != nil {
		return "", err
	}
	j.cached[namespace] = cachedToken{token: token, renewAt: j.now().Add(time.Duration(judgeTokenSeconds/2) * time.Second)}
	return token, nil
}

func (j *judgeIdentity) request(ctx context.Context, audience string) (string, error) {
	ns, name, err := j.self()
	if err != nil {
		return "", err
	}
	req := &authenticationv1.TokenRequest{Spec: authenticationv1.TokenRequestSpec{
		ExpirationSeconds: ptr.To(judgeTokenSeconds),
	}}
	if audience != "" {
		req.Spec.Audiences = []string{audience}
	}
	sa := &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns}}
	if err := j.c.SubResource(tokenSubResource).Create(ctx, sa, req); err != nil {
		return "", fmt.Errorf("asking for the operator's token for the judge: %w", err)
	}
	return req.Status.Token, nil
}

// self is the namespace and name of the operator's ServiceAccount, from its own token's subject.
func (j *judgeIdentity) self() (namespace, name string, err error) {
	path := j.ownToken
	if path == "" {
		path = ownTokenFile
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", "", fmt.Errorf("read the operator's own token: %w", err)
	}
	return subjectOf(strings.TrimSpace(string(raw)))
}

// subjectOf reads the ServiceAccount a token names. The token is the operator's own, so its
// signature is not checked here.
func subjectOf(jwt string) (namespace, name string, err error) {
	parts := strings.Split(jwt, ".")
	if len(parts) != 3 {
		return "", "", fmt.Errorf("the operator's own token is not a JWT")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", "", fmt.Errorf("the operator's own token cannot be read: %w", err)
	}
	var claims struct {
		Sub string `json:"sub"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil {
		return "", "", fmt.Errorf("the operator's own token cannot be read: %w", err)
	}
	ns, sa, ok := strings.Cut(strings.TrimPrefix(claims.Sub, saSubjectPrefix), ":")
	if !strings.HasPrefix(claims.Sub, saSubjectPrefix) || !ok || ns == "" || sa == "" {
		return "", "", fmt.Errorf("the operator's own token names %q, not a ServiceAccount", claims.Sub)
	}
	return ns, sa, nil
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
		return nil, err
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
