/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package controller

import (
	"context"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

const (
	adminTestNS         = "crew-a"
	adminTestGateway    = "gw"
	adminTestSecret     = "gw-admin-token"
	adminTestPolicy     = "gw-admin"
	adminTestUID        = "uid-gw"
	adminTestOperatorNS = "kubemoot-ops"
	adminTestToolsMCP   = "tools-mcp"
)

func adminTestGW() *kubemootv1alpha1.MCPGateway {
	return &kubemootv1alpha1.MCPGateway{
		ObjectMeta: metav1.ObjectMeta{Name: adminTestGateway, Namespace: adminTestNS, UID: adminTestUID},
		Spec:       kubemootv1alpha1.MCPGatewaySpec{Implementation: kubemootv1alpha1.ImplementationKubemoot},
	}
}

func adminTestReconciler(t *testing.T, rt http.RoundTripper, objs ...client.Object) *MCPGatewayReconciler {
	t.Helper()
	cl := fake.NewClientBuilder().WithScheme(gatewayScheme(t)).WithObjects(objs...).Build()
	return &MCPGatewayReconciler{Client: cl, Scheme: gatewayScheme(t), ConfigCache: NewConfigCache(),
		HTTPClient: &http.Client{Transport: rt}}
}

func readAdminSecret(t *testing.T, r *MCPGatewayReconciler) *corev1.Secret {
	t.Helper()
	secret := &corev1.Secret{}
	if err := r.Get(context.Background(), types.NamespacedName{Namespace: adminTestNS, Name: adminTestSecret}, secret); err != nil {
		t.Fatalf("admin token secret: %v", err)
	}
	return secret
}

func TestAdminTokenSecretIsCreatedOnceAndReused(t *testing.T) {
	r := adminTestReconciler(t, nil)
	gw := adminTestGW()
	ctx := context.Background()

	if err := r.ensureAdminTokenSecret(ctx, gw); err != nil {
		t.Fatal(err)
	}
	first := readAdminSecret(t, r)
	token := string(first.Data[gatewayAdminTokenKey])
	if len(token) < 40 {
		t.Fatalf("token too short to be random: %q", token)
	}
	if len(first.OwnerReferences) != 1 || first.OwnerReferences[0].Name != adminTestGateway {
		t.Fatalf("secret is not owned by the MCPGateway: %+v", first.OwnerReferences)
	}

	for range 3 {
		if err := r.ensureAdminTokenSecret(ctx, gw); err != nil {
			t.Fatal(err)
		}
	}
	if got := string(readAdminSecret(t, r).Data[gatewayAdminTokenKey]); got != token {
		t.Errorf("token changed on reconcile: %q -> %q", token, got)
	}
}

func TestAdminTokensDifferPerGateway(t *testing.T) {
	a, err := generateAdminToken()
	if err != nil {
		t.Fatal(err)
	}
	b, _ := generateAdminToken()
	if a == b {
		t.Error("two generated tokens are equal")
	}
}

func TestAdminTokenSecretMissingTokenIsFilled(t *testing.T) {
	empty := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: adminTestSecret, Namespace: adminTestNS}}
	r := adminTestReconciler(t, nil, empty)
	if err := r.ensureAdminTokenSecret(context.Background(), adminTestGW()); err != nil {
		t.Fatal(err)
	}
	if len(readAdminSecret(t, r).Data[gatewayAdminTokenKey]) == 0 {
		t.Error("secret without a token was not filled")
	}
}

func TestAdminNetworkPolicyAdmitsOnlyTheOperatorToTheAdminPort(t *testing.T) {
	t.Setenv("OPERATOR_NAMESPACE", adminTestOperatorNS)
	r := adminTestReconciler(t, nil)
	gw := adminTestGW()
	if err := r.reconcileAdminAccess(context.Background(), gw); err != nil {
		t.Fatal(err)
	}
	policy := &networkingv1.NetworkPolicy{}
	if err := r.Get(context.Background(), types.NamespacedName{Namespace: adminTestNS, Name: adminTestPolicy}, policy); err != nil {
		t.Fatalf("network policy not rendered: %v", err)
	}
	if len(policy.Spec.Ingress) != 2 {
		t.Fatalf("want 2 ingress rules, got %d", len(policy.Spec.Ingress))
	}
	checkToolRule(t, policy.Spec.Ingress[0])
	checkAdminRule(t, policy.Spec.Ingress[1])
	if len(policy.OwnerReferences) != 1 {
		t.Error("policy is not owned by the MCPGateway")
	}
	// A second reconcile updates in place.
	if err := r.reconcileAdminAccess(context.Background(), gw); err != nil {
		t.Fatalf("second reconcile: %v", err)
	}
}

func checkToolRule(t *testing.T, rule networkingv1.NetworkPolicyIngressRule) {
	t.Helper()
	if rule.Ports[0].Port.IntVal != 8080 || len(rule.From) != 3 {
		t.Fatalf("tool port must admit three peers, the agent pods, the calling servers and the operator namespace: %+v", rule)
	}
	for i, label := range []string{labelComponent, labelGatewayCaller} {
		peer := rule.From[i]
		if peer.PodSelector == nil || peer.NamespaceSelector != nil || peer.PodSelector.MatchLabels[label] == "" {
			t.Errorf("peer %d must be pods of the policy's own namespace labelled %s: %+v", i, label, peer)
		}
	}
	if got := rule.From[2].NamespaceSelector.MatchLabels[namespaceNameLabel]; got != adminTestOperatorNS || rule.From[2].PodSelector != nil {
		t.Errorf("third peer must be the operator namespace %q: %+v", adminTestOperatorNS, rule.From[2])
	}
}

func checkAdminRule(t *testing.T, rule networkingv1.NetworkPolicyIngressRule) {
	t.Helper()
	if rule.Ports[0].Port.IntVal != 8081 || len(rule.From) != 1 {
		t.Fatalf("admin port rule wrong: %+v", rule)
	}
	peer := rule.From[0]
	if peer.NamespaceSelector.MatchLabels[namespaceNameLabel] != adminTestOperatorNS ||
		peer.PodSelector.MatchLabels[controlPlaneLabel] != controllerManagerValue {
		t.Errorf("admin port is not restricted to the operator pod: %+v", peer)
	}
}

func assertNamespaceAndOperator(t *testing.T, rule networkingv1.NetworkPolicyIngressRule) {
	t.Helper()
	if len(rule.From) != 2 || rule.From[0].PodSelector == nil || len(rule.From[0].PodSelector.MatchLabels) != 0 {
		t.Errorf("another implementation's tool port admits its namespace and the operator: %+v", rule)
	}
}

func TestContextForgeGetsNoAdminPortAndANarrowedToolPort(t *testing.T) {
	t.Setenv("OPERATOR_NAMESPACE", adminTestOperatorNS)
	gw := adminTestGW()
	gw.Spec.Implementation = kubemootv1alpha1.ImplementationContextForge
	r := adminTestReconciler(t, nil)
	if err := r.reconcileAdminAccess(context.Background(), gw); err != nil {
		t.Fatal(err)
	}
	list := &networkingv1.NetworkPolicyList{}
	if err := r.List(context.Background(), list); err != nil || len(list.Items) != 1 {
		t.Fatalf("want the tool port policy only, got %v err %v", list.Items, err)
	}
	if rules := list.Items[0].Spec.Ingress; len(rules) != 1 {
		t.Errorf("a gateway without an admin port has one rule, the tool port: %+v", rules)
	} else {
		assertNamespaceAndOperator(t, rules[0])
	}
	secrets := &corev1.SecretList{}
	if err := r.List(context.Background(), secrets); err != nil || len(secrets.Items) != 0 {
		t.Errorf("a gateway without an admin port gets no token Secret: %v err %v", secrets.Items, err)
	}
	if gatewayAdminPort(gw) != gatewayToolPort(gw) {
		t.Error("contextforge must keep one port")
	}
}

func TestUpgradeNarrowsAnExistingOpenToolPortPolicy(t *testing.T) {
	t.Setenv("OPERATOR_NAMESPACE", adminTestOperatorNS)
	tcp := corev1.ProtocolTCP
	port := intstr.FromInt32(8080)
	old := &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{Name: adminTestPolicy, Namespace: adminTestNS},
		Spec: networkingv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{MatchLabels: gatewayLabels(adminTestGW())},
			Ingress: []networkingv1.NetworkPolicyIngressRule{
				{Ports: []networkingv1.NetworkPolicyPort{{Protocol: &tcp, Port: &port}}},
			},
		},
	}
	r := adminTestReconciler(t, nil, old)
	if err := r.reconcileAdminAccess(context.Background(), adminTestGW()); err != nil {
		t.Fatal(err)
	}
	policy := &networkingv1.NetworkPolicy{}
	if err := r.Get(context.Background(), types.NamespacedName{Namespace: adminTestNS, Name: adminTestPolicy}, policy); err != nil {
		t.Fatal(err)
	}
	if len(policy.Spec.Ingress) != 2 {
		t.Fatalf("the old open policy must gain the admin rule: %+v", policy.Spec.Ingress)
	}
	checkToolRule(t, policy.Spec.Ingress[0])
}

func TestAdminPortAvoidsTheToolPort(t *testing.T) {
	gw := adminTestGW()
	if gatewayAdminPort(gw) != 8081 {
		t.Errorf("default admin port = %d", gatewayAdminPort(gw))
	}
	gw.Spec.Port = 8081
	if gatewayAdminPort(gw) == gatewayToolPort(gw) {
		t.Error("admin port collides with the tool port")
	}
}

func checkGatewayContainer(t *testing.T, container corev1.Container) {
	t.Helper()
	env := map[string]corev1.EnvVar{}
	for _, e := range container.Env {
		env[e.Name] = e
	}
	if env[envAdminPort].Value != "8081" {
		t.Errorf("admin port env = %q", env[envAdminPort].Value)
	}
	ref := env[envAdminToken].ValueFrom
	if env[envAdminToken].Value != "" || ref == nil || ref.SecretKeyRef.Name != adminTestSecret {
		t.Errorf("token must come from the secret, never inline: %+v", env[envAdminToken])
	}
	if len(container.Ports) != 2 || container.Ports[1].ContainerPort != 8081 {
		t.Errorf("container ports = %+v", container.Ports)
	}
	for _, probe := range []*corev1.Probe{container.LivenessProbe, container.ReadinessProbe} {
		if probe.HTTPGet.Port.IntVal != 8080 {
			t.Errorf("probes must stay on the tool port: %v", probe.HTTPGet.Port)
		}
	}

}

func TestDeploymentAndServiceCarryTheAdminPort(t *testing.T) {
	r := adminTestReconciler(t, nil)
	gw := adminTestGW()
	dep := r.buildDeployment(gw)
	container := dep.Spec.Template.Spec.Containers[0]

	checkGatewayContainer(t, container)

	svc, err := r.reconcileService(context.Background(), gw)
	if err != nil {
		t.Fatal(err)
	}
	if len(svc.Spec.Ports) != 2 || svc.Spec.Ports[1].Port != 8081 {
		t.Errorf("service ports = %+v", svc.Spec.Ports)
	}
}

type recordedCall struct {
	method, url, auth string
}

type recorder struct {
	mu    sync.Mutex
	calls []recordedCall
}

func (rec *recorder) RoundTrip(req *http.Request) (*http.Response, error) {
	rec.mu.Lock()
	rec.calls = append(rec.calls, recordedCall{req.Method, req.URL.String(), req.Header.Get("Authorization")})
	rec.mu.Unlock()
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("{}")), Header: http.Header{}}, nil
}

func TestOperatorCallsAdminRoutesOnTheAdminPortWithTheToken(t *testing.T) {
	rec := &recorder{}
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: adminTestSecret, Namespace: adminTestNS},
		Data:       map[string][]byte{gatewayAdminTokenKey: []byte("tok-123")},
	}
	r := adminTestReconciler(t, rec, secret)
	gw := adminTestGW()
	mcp := &kubemootv1alpha1.MCPServer{ObjectMeta: metav1.ObjectMeta{Name: adminTestToolsMCP, Namespace: adminTestNS}}
	mcp.Status.Endpoint = "http://" + adminTestToolsMCP + ".crew-a:8080"
	ctx := context.Background()

	if _, err := r.syncMCPServerRegistrations(ctx, gw, []kubemootv1alpha1.MCPServer{*mcp}); err != nil {
		t.Fatal(err)
	}
	r.scrapeGatewayFeedback(ctx, gw)
	if err := r.unregisterMCPServer(ctx, gw, "gone", 8081, "tok-123"); err != nil {
		t.Fatal(err)
	}

	if len(rec.calls) != 3 {
		t.Fatalf("calls = %+v", rec.calls)
	}
	for _, call := range rec.calls {
		if !strings.Contains(call.url, ":8081/admin/") {
			t.Errorf("admin call not on the admin port: %s", call.url)
		}
		if call.auth != "Bearer tok-123" {
			t.Errorf("%s %s sent auth %q", call.method, call.url, call.auth)
		}
	}
}

func tokenSecret(token string) *corev1.Secret {
	return &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: adminTestSecret, Namespace: adminTestNS},
		Data:       map[string][]byte{gatewayAdminTokenKey: []byte(token)},
	}
}

func TestChangedTokenChangesThePodTemplateAnnotation(t *testing.T) {
	r := adminTestReconciler(t, nil, tokenSecret("first-token"))
	gw := adminTestGW()
	ctx := context.Background()

	stamp := func() string {
		d := r.buildDeployment(gw)
		if err := r.stampAdminTokenHash(ctx, gw, d); err != nil {
			t.Fatal(err)
		}
		return d.Spec.Template.Annotations[adminTokenHashAnnotation]
	}
	first := stamp()
	if len(first) != adminTokenHashLen || strings.Contains(first, "first-token") {
		t.Fatalf("annotation %q is not a short hash", first)
	}
	if stamp() != first {
		t.Error("the annotation changed without the token changing")
	}
	secret := readAdminSecret(t, r)
	secret.Data[gatewayAdminTokenKey] = []byte("second-token")
	if err := r.Update(ctx, secret); err != nil {
		t.Fatal(err)
	}
	if stamp() == first {
		t.Error("a new token did not change the annotation")
	}
}

func TestSyncWithoutReadableTokenSendsNothing(t *testing.T) {
	rec := &recorder{}
	r := adminTestReconciler(t, rec)
	mcp := &kubemootv1alpha1.MCPServer{ObjectMeta: metav1.ObjectMeta{Name: adminTestToolsMCP, Namespace: adminTestNS}}
	mcp.Status.Endpoint = "http://" + adminTestToolsMCP + ".crew-a:8080"

	got, err := r.syncMCPServerRegistrations(context.Background(), adminTestGW(), []kubemootv1alpha1.MCPServer{*mcp})
	if err == nil {
		t.Fatal("expected an error when the token cannot be read")
	}
	if got != nil || len(rec.calls) != 0 {
		t.Errorf("requests were sent without a token: %+v", rec.calls)
	}
}

// staleReader reports NotFound once, as a cache that has not seen a new Secret would.
type staleReader struct {
	client.Reader
	missed bool
}

func (s *staleReader) Get(ctx context.Context, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
	if !s.missed {
		s.missed = true
		return apierrors.NewNotFound(schema.GroupResource{Resource: "secrets"}, key.Name)
	}
	return s.Reader.Get(ctx, key, obj, opts...)
}

func TestAlreadyExistsKeepsTheExistingToken(t *testing.T) {
	r := adminTestReconciler(t, nil, tokenSecret("winner-token"))
	r.APIReader = &staleReader{Reader: r.Client}

	if err := r.ensureAdminTokenSecret(context.Background(), adminTestGW()); err != nil {
		t.Fatal(err)
	}
	if got := string(readAdminSecret(t, r).Data[gatewayAdminTokenKey]); got != "winner-token" {
		t.Errorf("existing token was replaced: %q", got)
	}
}

func TestOperatorChartSetsOperatorNamespace(t *testing.T) {
	data, err := os.ReadFile("../../chart/kubemoot-operator/templates/deployment.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "name: OPERATOR_NAMESPACE") || !strings.Contains(string(data), "fieldPath: metadata.namespace") {
		t.Error("the chart does not set OPERATOR_NAMESPACE from the pod namespace")
	}
}
