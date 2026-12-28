package controller

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/internal/netpol"
	meshcontract "github.com/kubemoot/kubemoot/operator/pkg/mesh"
)

const (
	isoNS       = "iso-crew"
	isoTarget   = "metrics"
	isoAPIPort  = int32(6443)
	isoDNSPort  = int32(53)
	isoTargetAt = int32(9090)
)

// isoEgress reconciles the policies of a server and returns its egress policy, nil when it has none.
func isoEgress(t *testing.T, cfg netpol.Config, s *kubemootv1alpha1.MCPServer) *networkingv1.NetworkPolicy {
	t.Helper()
	scheme := gatewayScheme(t)
	if err := discoveryv1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	port := isoAPIPort
	cli := fake.NewClientBuilder().WithScheme(scheme).WithObjects(s,
		&corev1.Service{
			ObjectMeta: metav1.ObjectMeta{Name: isoTarget, Namespace: isoNS},
			Spec: corev1.ServiceSpec{
				Selector: map[string]string{"app": isoTarget},
				Ports:    []corev1.ServicePort{{Port: isoTargetAt}},
			},
		},
		&discoveryv1.EndpointSlice{
			ObjectMeta: metav1.ObjectMeta{Name: kubernetesServiceName, Namespace: metav1.NamespaceDefault,
				Labels: map[string]string{discoveryv1.LabelServiceName: kubernetesServiceName}},
			AddressType: discoveryv1.AddressTypeIPv4,
			Endpoints:   []discoveryv1.Endpoint{{Addresses: []string{"10.0.0.1"}}},
			Ports:       []discoveryv1.EndpointPort{{Port: &port}},
		}).Build()
	r := &MCPServerReconciler{Client: cli, Scheme: scheme, NetPol: &NetPolicySync{
		Client: cli, Scheme: scheme, Config: cfg, CiliumInstalled: func() bool { return false },
	}}
	if err := r.reconcileNetworkPolicies(context.Background(), s); err != nil {
		t.Fatalf("reconcileNetworkPolicies: %v", err)
	}
	list := &networkingv1.NetworkPolicyList{}
	if err := cli.List(context.Background(), list, client.InNamespace(isoNS)); err != nil {
		t.Fatal(err)
	}
	for i := range list.Items {
		if strings.HasSuffix(list.Items[i].Name, "-egress") {
			return &list.Items[i]
		}
	}
	return nil
}

func isoServer(isolated *kubemootv1alpha1.IsolatedExecution, egress *kubemootv1alpha1.EgressRules) *kubemootv1alpha1.MCPServer {
	return &kubemootv1alpha1.MCPServer{
		ObjectMeta: metav1.ObjectMeta{Name: "code-sandbox", Namespace: isoNS, UID: "iso-uid"},
		Spec: kubemootv1alpha1.MCPServerSpec{
			Image: specImage, Port: 3000, ServiceAccountName: "reader", IsolatedExecution: isolated, Egress: egress,
		},
	}
}

// isoAdmitted lists what a policy's egress rules admit, one "peer port" entry each.
func isoAdmitted(p *networkingv1.NetworkPolicy) []string {
	var out []string
	for _, rule := range p.Spec.Egress {
		for _, peer := range isoPeers(rule) {
			for _, port := range rule.Ports {
				out = append(out, fmt.Sprintf("%s %s", peer, port.Port.String()))
			}
			if len(rule.Ports) == 0 {
				out = append(out, peer+" any")
			}
		}
	}
	return out
}

func isoPeers(rule networkingv1.NetworkPolicyEgressRule) []string {
	if len(rule.To) == 0 {
		return []string{"anywhere"}
	}
	var peers []string
	for _, to := range rule.To {
		switch {
		case to.IPBlock != nil:
			peers = append(peers, to.IPBlock.CIDR)
		case to.PodSelector != nil:
			peers = append(peers, fmt.Sprint(to.PodSelector.MatchLabels))
		default:
			peers = append(peers, "namespace")
		}
	}
	return peers
}

func isoSorted(entries []string) string {
	return strings.Join(slices.Compact(slices.Sorted(slices.Values(entries))), "|")
}

func TestAServerThatRunsProgramsAlwaysHasItsOwnEgressRule(t *testing.T) {
	dns := fmt.Sprintf("map[k8s-app:kube-dns] %d", isoDNSPort)
	declared := &kubemootv1alpha1.EgressRules{AllowedServices: []kubemootv1alpha1.EgressService{{Name: isoTarget}}}
	target := fmt.Sprintf("map[app:%s] %d", isoTarget, isoTargetAt)
	api := fmt.Sprintf("10.0.0.1/32 %d", isoAPIPort)
	cases := map[string]struct {
		isolated *kubemootv1alpha1.IsolatedExecution
		egress   *kubemootv1alpha1.EgressRules
		want     []string
	}{
		"nothing declared": {isolated: &kubemootv1alpha1.IsolatedExecution{}},
		"ports only": {isolated: &kubemootv1alpha1.IsolatedExecution{},
			egress: &kubemootv1alpha1.EgressRules{Ports: []int32{80}}},
		"cluster access": {isolated: &kubemootv1alpha1.IsolatedExecution{ClusterAccess: true}, want: []string{dns, api}},
		"declared":       {isolated: &kubemootv1alpha1.IsolatedExecution{}, egress: declared, want: []string{dns, target}},
	}
	for _, mode := range []netpol.EgressMode{netpol.EgressOff, netpol.EgressDeclared, "bogus"} {
		for name, c := range cases {
			t.Run(fmt.Sprintf("%s/%s", mode, name), func(t *testing.T) {
				expectAdmits(t, isoEgress(t, gwEgressConfig(mode), isoServer(c.isolated, c.egress)), c.want)
			})
		}
	}
}

// expectAdmits fails unless the policy is an egress policy that admits exactly want: no gateway, no
// other server and no bus beyond it.
func expectAdmits(t *testing.T, p *networkingv1.NetworkPolicy, want []string) {
	t.Helper()
	if p == nil {
		t.Fatal("no egress policy")
	}
	if len(p.Spec.PolicyTypes) != 1 || p.Spec.PolicyTypes[0] != networkingv1.PolicyTypeEgress {
		t.Errorf("policy types %v", p.Spec.PolicyTypes)
	}
	if got, expected := isoSorted(isoAdmitted(p)), isoSorted(want); got != expected {
		t.Errorf("admits %q, want %q", got, expected)
	}
}

func TestAServerWithoutIsolatedExecutionKeepsTheChartsEgressMode(t *testing.T) {
	declared := &kubemootv1alpha1.EgressRules{}
	for name, c := range map[string]struct {
		mode   netpol.EgressMode
		egress *kubemootv1alpha1.EgressRules
		policy bool
	}{
		"off":                      {mode: netpol.EgressOff, egress: declared},
		"declared, nothing said":   {mode: netpol.EgressDeclared},
		"declared, rules declared": {mode: netpol.EgressDeclared, egress: declared, policy: true},
	} {
		t.Run(name, func(t *testing.T) {
			if got := isoEgress(t, gwEgressConfig(c.mode), isoServer(nil, c.egress)) != nil; got != c.policy {
				t.Errorf("egress policy %v, want %v", got, c.policy)
			}
		})
	}
}

func TestNetworkPoliciesTurnedOffMakeNoEgressRule(t *testing.T) {
	cfg := gwEgressConfig(netpol.EgressOff)
	cfg.Enabled = false
	if p := isoEgress(t, cfg, isoServer(&kubemootv1alpha1.IsolatedExecution{}, nil)); p != nil {
		t.Errorf("made %s with network policies turned off", p.Name)
	}
}

func TestTheEgressRuleIsAppliedBeforeAProgramPodIsMade(t *testing.T) {
	r := &MCPServerReconciler{}
	// With no NetPolicySync nothing is applied; what is asserted is which call point acts.
	for name, c := range map[string]struct {
		server    *kubemootv1alpha1.MCPServer
		beforePod bool
	}{
		"programs": {isoServer(&kubemootv1alpha1.IsolatedExecution{}, nil), true},
		"plain":    {isoServer(nil, nil), false},
	} {
		if got := appliesPoliciesAt(c.server, c.beforePod); !got {
			t.Errorf("%s: not applied where it should be", name)
		}
		if got := appliesPoliciesAt(c.server, !c.beforePod); got {
			t.Errorf("%s: applied twice", name)
		}
		if err := r.reconcileNetworkPoliciesAt(context.Background(), c.server, c.beforePod); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestTheRunnerIsNeverHandedTheServersBusCredential(t *testing.T) {
	s := isoServer(&kubemootv1alpha1.IsolatedExecution{}, nil)
	s.Spec.Transport = kubemootv1alpha1.TransportHTTP
	s.Annotations = map[string]string{AnnotationNATSConnection: meshcontract.ComponentWorkspace, AnnotationNATSCrew: "pilot"}
	pod := (&MCPServerReconciler{ConfigCache: NewConfigCache()}).buildDeployment(s).Spec.Template.Spec
	if len(pod.Containers) != 2 || pod.Containers[1].Name != runnerContainerName {
		t.Fatalf("containers %v", pod.Containers)
	}
	if server := busSettings(pod.Containers[0]); len(server) == 0 {
		t.Fatal("the server container has no bus credential, so this test shows nothing")
	}
	if got := busSettings(pod.Containers[1]); len(got) != 0 {
		t.Errorf("runner has %v", got)
	}
}

// busSettings are the container's variables and mounts that belong to the bus.
func busSettings(c corev1.Container) []string {
	var out []string
	for _, e := range c.Env {
		if strings.Contains(e.Name, "NATS") {
			out = append(out, e.Name)
		}
	}
	for _, m := range c.VolumeMounts {
		if strings.Contains(m.Name, "nats") {
			out = append(out, m.Name)
		}
	}
	return out
}
