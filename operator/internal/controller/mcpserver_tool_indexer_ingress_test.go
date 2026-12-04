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
	"testing"

	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/utils/ptr"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/internal/netpol"
)

func ingressTestConfig() netpol.Config {
	return netpol.Config{Enabled: true, Ingress: true, OperatorNamespace: defaultOperatorNamespace}
}

func registryServer(name, ns string, transport kubemootv1alpha1.MCPTransport, port int32) *kubemootv1alpha1.MCPServer {
	return &kubemootv1alpha1.MCPServer{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns},
		Spec: kubemootv1alpha1.MCPServerSpec{
			Transport: transport, Port: port, Registry: &kubemootv1alpha1.RegistryConfig{Enabled: ptr.To(true)},
		},
	}
}

// The policy of a server admits the pods of the indexer Job the operator really builds for the
// server's own tool index, and not the Job of another RAGSource in the namespace.
func TestAServersPolicyAdmitsExactlyItsOwnToolIndexersJob(t *testing.T) {
	srv := registryServer("fetch-mcp", "tools", kubemootv1alpha1.TransportHTTP, 0)
	policy, ok := netpol.MCPServerIngress(ingressTestConfig(), mcpServerIngressSpec(srv))[0].(*networkingv1.NetworkPolicy)
	if !ok {
		t.Fatal("the ingress policy is not a NetworkPolicy")
	}
	from := policy.Spec.Ingress[0].From
	sel, err := metav1.LabelSelectorAsSelector(from[len(from)-1].PodSelector)
	if err != nil {
		t.Fatal(err)
	}

	r := &RAGSourceReconciler{Client: rbacTestClient(t), ConfigCache: NewConfigCache()}
	em := &kubemootv1alpha1.EmbeddingModel{ObjectMeta: metav1.ObjectMeta{Name: FallbackEmbeddingModel, Namespace: "tools"}}
	own := buildMCPServerToolIndexRAGSource(srv, FallbackEmbeddingModel)
	ownJob := r.buildIndexingJob(own, em, own.Name+"-indexer-1")
	if !sel.Matches(labels.Set(ownJob.Spec.Template.Labels)) {
		t.Errorf("the indexer of %s is not admitted: its pod labels %v", own.Name, ownJob.Spec.Template.Labels)
	}
	other := &kubemootv1alpha1.RAGSource{ObjectMeta: metav1.ObjectMeta{Name: npDocs, Namespace: "tools"}}
	otherJob := r.buildIndexingJob(other, em, npDocs+"-indexer-1")
	if sel.Matches(labels.Set(otherJob.Spec.Template.Labels)) {
		t.Errorf("the indexer of another RAGSource is admitted: its pod labels %v", otherJob.Spec.Template.Labels)
	}
}

// The port the policy admits is the port the tool index reads: both come from the Service.
func TestThePolicyPortIsThePortTheToolIndexReads(t *testing.T) {
	for name, srv := range map[string]*kubemootv1alpha1.MCPServer{
		"http, default port":      registryServer("a", "ns", kubemootv1alpha1.TransportHTTP, 0),
		"http, its own port":      registryServer("b", "ns", kubemootv1alpha1.TransportHTTP, 9100),
		"stdio through the proxy": registryServer("c", "ns", kubemootv1alpha1.TransportStdio, 0),
	} {
		spec := mcpServerIngressSpec(srv)
		if want := toolIndexEndpoint(srv); want != "http://"+boundedName(srv.Name)+".ns:"+itoa(int(spec.Port)) {
			t.Errorf("%s: the tool index reads %s but the policy admits port %d", name, want, spec.Port)
		}
	}
	if got := mcpServerIngressSpec(registryServer("c", "ns", kubemootv1alpha1.TransportStdio, 0)).Port; got != 8080 {
		t.Errorf("a stdio server behind the proxy is on the bridge port 8080, got %d", got)
	}
}

func TestAServerWithoutAToolIndexAdmitsNoIndexer(t *testing.T) {
	srv := registryServer("quiet", "ns", kubemootv1alpha1.TransportHTTP, 0)
	srv.Spec.Registry.Enabled = ptr.To(false)
	if got := mcpServerIngressSpec(srv).ToolIndex; got != "" {
		t.Errorf("tool index = %q, want none when the registry is off", got)
	}
	srv.Spec.Registry = nil
	if got := mcpServerIngressSpec(srv).ToolIndex; got != "" {
		t.Errorf("tool index = %q, want none without a registry", got)
	}
}

// The label and component the policy selects are the ones the RAGSource controller puts on its
// indexer pods; the two packages name them separately.
func TestTheIndexerLabelsThePolicySelectsAreTheOnesTheJobCarries(t *testing.T) {
	if netpol.LabelRAGSource != labelRAGSource || netpol.ComponentIndexer != componentIndexer {
		t.Errorf("netpol selects %s=%s, the controller labels %s=%s", netpol.LabelRAGSource, netpol.ComponentIndexer, labelRAGSource, componentIndexer)
	}
}
