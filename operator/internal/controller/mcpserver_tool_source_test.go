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
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"k8s.io/client-go/tools/events"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// A tool server is not a registry: its tool index asks the server for its tools, and the transport is the
// one the server speaks (the stdio bridge's SSE, or streamable HTTP).
func TestAToolIndexReadsTheServerNotARegistry(t *testing.T) {
	for name, tc := range map[string]struct {
		server    *kubemootv1alpha1.MCPServer
		transport string
		url       string
	}{
		"an HTTP server":        {registryServer("fetch", "tools", kubemootv1alpha1.TransportHTTP, 9100), "streamable-http", "http://fetch.tools:9100"},
		"a stdio server behind": {registryServer("nats", "tools", kubemootv1alpha1.TransportStdio, 0), "sse", "http://nats.tools:8080"},
	} {
		rs := buildMCPServerToolIndexRAGSource(tc.server, FallbackEmbeddingModel)
		src := rs.Spec.Source
		if src.Type != kubemootv1alpha1.RAGSourceTypeMCPServer || src.MCPRegistry != nil || src.MCPServer == nil {
			t.Fatalf("%s: source = %+v, want an mcp-server source and no registry", name, src)
		}
		if src.MCPServer.URL != tc.url || src.MCPServer.Transport != tc.transport || src.MCPServer.Name != tc.server.Name {
			t.Errorf("%s: mcpServer = %+v, want %s over %s named %s", name, *src.MCPServer, tc.url, tc.transport, tc.server.Name)
		}
	}
}

// The indexer Job gets the server, its transport and its name, never a registry address.
func TestTheToolIndexJobIsToldTheServerNotARegistry(t *testing.T) {
	rs := buildMCPServerToolIndexRAGSource(registryServer("fetch", "tools", kubemootv1alpha1.TransportStdio, 0), FallbackEmbeddingModel)
	env := map[string]string{}
	for _, e := range buildSourceTypeEnv(rs) {
		env[e.Name] = e.Value
	}
	if env["KUBEMOOT_MCP_SERVER_URL"] != "http://fetch.tools:8080" || env["KUBEMOOT_MCP_SERVER_TRANSPORT"] != "sse" || env["KUBEMOOT_MCP_SERVER_NAME"] != "fetch" {
		t.Errorf("env = %v", env)
	}
	if _, ok := env["KUBEMOOT_MCP_REGISTRY_URL"]; ok {
		t.Errorf("a tool server is not a registry, but the Job is given a registry address: %v", env)
	}
}

// A tool index an earlier release made as a registry source is brought to the server source, and the
// registry it named is gone, so the indexer stops calling GET /servers on a tool server.
func TestAnExistingRegistryToolIndexBecomesAServerSource(t *testing.T) {
	srv := registryServer("fetch", "tools", kubemootv1alpha1.TransportHTTP, 0)
	old := buildMCPServerToolIndexRAGSource(srv, FallbackEmbeddingModel)
	old.Spec.Source = kubemootv1alpha1.SourceConfig{
		Type:        kubemootv1alpha1.RAGSourceTypeMCPRegistry,
		MCPRegistry: &kubemootv1alpha1.RAGMCPRegistrySource{URL: "http://fetch.tools:3000", Type: registryTypeCustom},
	}
	cl := fake.NewClientBuilder().WithScheme(gatewayScheme(t)).WithObjects(old).Build()
	r := &MCPServerReconciler{Client: cl, Scheme: gatewayScheme(t), ConfigCache: configWithDefault(FallbackEmbeddingModel)}
	if err := r.ensureToolIndexed(context.Background(), srv); err != nil {
		t.Fatal(err)
	}
	got := getRAG(t, cl, "tools", old.Name).Spec.Source
	if got.Type != kubemootv1alpha1.RAGSourceTypeMCPServer || got.MCPRegistry != nil || got.MCPServer == nil || got.MCPServer.Transport != "streamable-http" {
		t.Errorf("source = %+v, want the mcp-server source and no registry", got)
	}
}

// ---- a server that stops having a tool index loses its RAGSource ----

func staleIndexFixture(t *testing.T, srv *kubemootv1alpha1.MCPServer, extra ...client.Object) (*MCPServerReconciler, client.Client) {
	t.Helper()
	own := buildMCPServerToolIndexRAGSource(srv, FallbackEmbeddingModel)
	own.OwnerReferences = []metav1.OwnerReference{*metav1.NewControllerRef(srv, kubemootv1alpha1.GroupVersion.WithKind("MCPServer"))}
	cl := fake.NewClientBuilder().WithScheme(gatewayScheme(t)).WithObjects(append([]client.Object{own}, extra...)...).Build()
	return &MCPServerReconciler{Client: cl, Scheme: gatewayScheme(t), ConfigCache: configWithDefault(FallbackEmbeddingModel)}, cl
}

func toolIndexExists(cl client.Client, srv *kubemootv1alpha1.MCPServer) bool {
	err := cl.Get(context.Background(), types.NamespacedName{Namespace: srv.Namespace, Name: mcpServerToolIndexName(srv)}, &kubemootv1alpha1.RAGSource{})
	return err == nil
}

func TestAServerThatStopsHavingAToolIndexLosesItsRAGSource(t *testing.T) {
	stdioNoProxy := func(s *kubemootv1alpha1.MCPServer) {
		s.Spec.Transport = kubemootv1alpha1.TransportStdio
		s.Spec.ProxyInjection = &kubemootv1alpha1.ProxyInjectionConfig{Enabled: ptr.To(false)}
	}
	registryOff := func(s *kubemootv1alpha1.MCPServer) { s.Spec.Registry.Enabled = ptr.To(false) }
	noRegistry := func(s *kubemootv1alpha1.MCPServer) { s.Spec.Registry = nil }
	external := func(s *kubemootv1alpha1.MCPServer) { s.Spec.ExternalEndpoint = "https://mcp.example.com" }
	for name, change := range map[string]func(*kubemootv1alpha1.MCPServer){
		"moved to stdio with the proxy off": stdioNoProxy, "the registry was turned off": registryOff,
		"the registry was removed": noRegistry, "became an external server": external,
	} {
		srv := registryServer("fetch", "tools", kubemootv1alpha1.TransportHTTP, 0)
		r, cl := staleIndexFixture(t, srv)
		r.retireStaleToolIndex(context.Background(), srv)
		if !toolIndexExists(cl, srv) {
			t.Fatalf("%s: a server that still has a tool index lost it", name)
		}
		change(srv)
		r.retireStaleToolIndex(context.Background(), srv)
		if toolIndexExists(cl, srv) {
			t.Errorf("%s: the stale tool index RAGSource was not removed", name)
		}
	}
}

func TestAPersonMadeRAGSourceUnderTheToolIndexNameIsNotRemoved(t *testing.T) {
	srv := registryServer("fetch", "tools", kubemootv1alpha1.TransportHTTP, 0)
	srv.Spec.Registry = nil
	mine := personMade("tools", mcpServerToolIndexName(srv))
	cl := fake.NewClientBuilder().WithScheme(gatewayScheme(t)).WithObjects(mine).Build()
	r := &MCPServerReconciler{Client: cl, Scheme: gatewayScheme(t), ConfigCache: configWithDefault(FallbackEmbeddingModel)}

	r.retireStaleToolIndex(context.Background(), srv)

	if !toolIndexExists(cl, srv) {
		t.Error("a RAGSource a person made was removed")
	}
}

// The credential the server's registry names for the gateway is the one the tool index uses: the Secret and the header
// are on the source, and the indexer Job takes both keys from the Secret without needing both to exist.
const (
	toolAuthSecret = "fetch-auth"
	toolAuthHeader = "X-Tool-Key"
)

func authedToolIndex(t *testing.T) *kubemootv1alpha1.RAGSource {
	t.Helper()
	srv := registryServer("fetch", "tools", kubemootv1alpha1.TransportHTTP, 0)
	srv.Spec.Registry.AuthSecretRef = toolAuthSecret
	srv.Spec.Registry.AuthHeader = toolAuthHeader
	rs := buildMCPServerToolIndexRAGSource(srv, FallbackEmbeddingModel)
	if got := rs.Spec.Source.MCPServer; got.AuthSecretRef != toolAuthSecret || got.AuthHeader != toolAuthHeader {
		t.Fatalf("source = %+v", got)
	}
	return rs
}

func TestTheToolIndexUsesTheCredentialTheServerAsksFor(t *testing.T) {
	env := map[string]corev1.EnvVar{}
	for _, e := range buildSourceTypeEnv(authedToolIndex(t)) {
		env[e.Name] = e
	}
	for name, key := range map[string]string{"KUBEMOOT_MCP_SERVER_BEARER_TOKEN": "bearer-token", "KUBEMOOT_MCP_SERVER_API_KEY": "api-key"} {
		ref := env[name].ValueFrom
		if ref == nil || ref.SecretKeyRef.Name != toolAuthSecret || ref.SecretKeyRef.Key != key || ref.SecretKeyRef.Optional == nil || !*ref.SecretKeyRef.Optional {
			t.Errorf("%s = %+v, want the optional key %s of %s", name, env[name], key, toolAuthSecret)
		}
	}
	if env["KUBEMOOT_MCP_SERVER_AUTH_HEADER"].Value != toolAuthHeader {
		t.Errorf("auth header = %q", env["KUBEMOOT_MCP_SERVER_AUTH_HEADER"].Value)
	}
}

func TestAServerWithNoCredentialIsGivenNone(t *testing.T) {
	srv := registryServer("fetch", "tools", kubemootv1alpha1.TransportHTTP, 0)
	for _, e := range buildSourceTypeEnv(buildMCPServerToolIndexRAGSource(srv, FallbackEmbeddingModel)) {
		if strings.Contains(e.Name, "BEARER") || strings.Contains(e.Name, "API_KEY") {
			t.Errorf("a server with no credential was given %s", e.Name)
		}
	}
}

// Only a RAGSource the owner controls is deleted; the labels alone, which a person can copy, are not enough.
func TestAGeneratedLookingRAGSourceTheOwnerDoesNotControlIsNotDeleted(t *testing.T) {
	srv := registryServer("fetch", "tools", kubemootv1alpha1.TransportHTTP, 0)
	srv.Spec.Registry = nil
	copied := buildMCPServerToolIndexRAGSource(registryServer("fetch", "tools", kubemootv1alpha1.TransportHTTP, 0), FallbackEmbeddingModel)
	cl := fake.NewClientBuilder().WithScheme(gatewayScheme(t)).WithObjects(copied).Build() // the labels, no controller reference
	r := &MCPServerReconciler{Client: cl, Scheme: gatewayScheme(t), ConfigCache: configWithDefault(FallbackEmbeddingModel)}

	r.retireStaleToolIndex(context.Background(), srv)

	if !toolIndexExists(cl, srv) {
		t.Error("a RAGSource that only carries the generated labels was deleted")
	}
}

// A generated RAGSource the API server refuses as invalid (an old CRD after a helm upgrade) is reported on the owner with
// what to do; other errors are not that.
func TestAnInvalidGeneratedRAGSourceTellsTheOwnerToApplyTheCRDs(t *testing.T) {
	srv := registryServer("fetch", "tools", kubemootv1alpha1.TransportHTTP, 0)
	old := buildMCPServerToolIndexRAGSource(srv, FallbackEmbeddingModel)
	old.OwnerReferences = []metav1.OwnerReference{*metav1.NewControllerRef(srv, kubemootv1alpha1.GroupVersion.WithKind("MCPServer"))}
	old.Spec.Source = kubemootv1alpha1.SourceConfig{Type: kubemootv1alpha1.RAGSourceTypeMCPRegistry,
		MCPRegistry: &kubemootv1alpha1.RAGMCPRegistrySource{URL: "http://fetch.tools:3000"}}
	rec := events.NewFakeRecorder(4)
	for name, fail := range map[string]error{
		testInvalid: apierrors.NewInvalid(schema.GroupKind{Group: "kubemoot.ai", Kind: "RAGSource"}, old.Name,
			field.ErrorList{field.NotSupported(field.NewPath("spec", "source", "type"), "mcp-server", []string{"mcp-registry"})}),
		"unavailable": apierrors.NewServiceUnavailable("down"),
	} {
		cl := fake.NewClientBuilder().WithScheme(gatewayScheme(t)).WithObjects(old.DeepCopy()).WithInterceptorFuncs(interceptor.Funcs{
			Patch: func(context.Context, client.WithWatch, client.Object, client.Patch, ...client.PatchOption) error {
				return fail
			},
		}).Build()
		r := &MCPServerReconciler{Client: cl, Scheme: gatewayScheme(t), ConfigCache: configWithDefault(FallbackEmbeddingModel), Recorder: rec}
		if err := r.ensureToolIndexed(context.Background(), srv); err == nil {
			t.Fatalf("%s: the refusal must still be an error to retry", name)
		}
		select {
		case ev := <-rec.Events:
			if name == "unavailable" || !strings.Contains(ev, reasonRAGSourceRejected) || !strings.Contains(ev, "kubectl apply") {
				t.Errorf("%s: event %q", name, ev)
			}
		default:
			if name == testInvalid {
				t.Error("an invalid RAGSource was not reported on the owner")
			}
		}
	}
}
