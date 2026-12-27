/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package controller

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/metadata"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

const (
	mootMemoryResource = "moot-memory"
	mootMemoryPath     = aggregatedBase + "/namespaces/" + tenantNS + "/" + mootMemoryResource
)

// namespacedCollections are the resources the namespace controller could address: the
// namespaced ones that are not subresources.
func namespacedCollections() []metav1.APIResource {
	out := []metav1.APIResource{}
	for _, r := range reportsDiscovery().APIResources {
		if r.Namespaced && !strings.Contains(r.Name, "/") {
			out = append(out, r)
		}
	}
	return out
}

func TestDiscoveryOffersTheNamespaceControllerNothingToDelete(t *testing.T) {
	for _, r := range namespacedCollections() {
		if slices.Contains(r.Verbs, "delete") || slices.Contains(r.Verbs, "deletecollection") {
			t.Errorf("%s lists %v: a namespace deletion would wait on it", r.Name, r.Verbs)
		}
	}
}

// metadataClientFor is the namespace controller's client, calling the aggregated listener as
// the API server forwards it.
func metadataClientFor(t *testing.T, f *aggregatedFixture) metadata.Interface {
	t.Helper()
	cert := f.proxyCert(t)
	handler := f.server.Handler()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		forwarded := proxyRequestAs(r.Method, r.URL.String(), cert)
		forwarded.Body = r.Body
		handler.ServeHTTP(w, forwarded)
	}))
	t.Cleanup(server.Close)
	client, err := metadata.NewForConfig(&rest.Config{Host: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	return client
}

// The namespace controller reads only 405 and 404 as "unsupported"; any other error keeps the
// namespace Terminating. It may send these from a discovery document read earlier, so they are
// answered so whether or not the caller has any right, and no access review is made.
func TestTheNamespaceControllersRequestsAreUnsupportedForEveryCaller(t *testing.T) {
	for name, allowed := range map[string]bool{"refused": false, "allowed": true} {
		t.Run(name, func(t *testing.T) {
			f := newAggregatedFixture(t, allowed)
			resource := schema.GroupVersionResource{Group: ReportsAPIGroup, Version: ReportsAPIVersion, Resource: mootMemoryResource}
			collection := metadataClientFor(t, f).Resource(resource).Namespace(tenantNS)
			background := metav1.DeletePropagationBackground
			err := collection.DeleteCollection(context.Background(),
				metav1.DeleteOptions{PropagationPolicy: &background}, metav1.ListOptions{})
			if !apierrors.IsMethodNotSupported(err) {
				t.Errorf("deletecollection: %v, want 405", err)
			}
			if _, err := collection.List(context.Background(), metav1.ListOptions{}); !apierrors.IsMethodNotSupported(err) {
				t.Errorf("list: %v, want 405", err)
			}
			if len(*f.asked) != 0 {
				t.Errorf("access reviews = %d, want 0", len(*f.asked))
			}
		})
	}
}

// deleteMootMemory is a DELETE of the collection as the API server forwards it.
func deleteMootMemory(t *testing.T, f *aggregatedFixture, body, contentType string) *httptest.ResponseRecorder {
	t.Helper()
	r := proxyRequestAs(http.MethodDelete, mootMemoryPath, f.proxyCert(t))
	r.Body = io.NopCloser(strings.NewReader(body))
	if contentType != "" {
		r.Header.Set("Content-Type", contentType)
	}
	return f.serve(r)
}

func TestACollectionDeleteWithAnyBodyIsUnsupported(t *testing.T) {
	for name, body := range map[string]string{
		"malformed":  "{not json",
		"kind-less":  "{}",
		"protobuf":   "k8s\x00\x01",
		"oversized":  strings.Repeat(" ", 1<<20),
		"whitespace": "\n",
	} {
		t.Run(name, func(t *testing.T) {
			f := newAggregatedFixture(t, true)
			if rec := deleteMootMemory(t, f, body, ""); rec.Code != http.StatusMethodNotAllowed {
				t.Errorf("status = %d, want 405: %s", rec.Code, rec.Body)
			}
			if len(*f.asked) != 0 {
				t.Errorf("access reviews = %d, want 0", len(*f.asked))
			}
		})
	}
}

// A DELETE with no body is the clear of the Moot's memory, and is still authorized.
func TestClearingTheMootsMemoryIsStillAuthorized(t *testing.T) {
	for name, contentType := range map[string]string{"bare": "", "with a content type": "application/json"} {
		t.Run(name, func(t *testing.T) {
			f := newAggregatedFixture(t, false)
			if rec := deleteMootMemory(t, f, "", contentType); rec.Code != http.StatusForbidden {
				t.Errorf("status = %d, want 403: %s", rec.Code, rec.Body)
			}
			if len(*f.asked) != 1 {
				t.Errorf("access reviews = %d, want 1", len(*f.asked))
			}
		})
	}
}

func TestAnAllowedBodilessDeleteClearsTheMootsMemory(t *testing.T) {
	for name, contentType := range map[string]string{"bare": "", "with a content type": "application/json"} {
		t.Run(name, func(t *testing.T) {
			editor := &fakeEditor{facts: 2}
			f := newAggregatedFixture(t, true)
			f.server.Reports.Edit = fixedStore[MemoryEditor](editor)
			f.server.Reports.Client = fake.NewClientBuilder().WithScheme(editScheme()).WithObjects(mootIn(tenantNS)).Build()
			if rec := deleteMootMemory(t, f, "", contentType); rec.Code != http.StatusOK {
				t.Errorf("status = %d: %s", rec.Code, rec.Body)
			}
			if len(editor.calls) != 1 {
				t.Errorf("store calls = %v, want one clear", editor.calls)
			}
		})
	}
}

func TestOnlyNamespacedCollectionsRefuseDeleteCollection(t *testing.T) {
	for path, want := range map[string]bool{
		"/namespaces/{namespace}/moot-memory":               true,
		"/namespaces/{namespace}/moot-memory/{topic}/{key}": false,
		"/namespaces/{namespace}/crews/{crew}/memory":       false,
		"/componentstatuses":                                false,
	} {
		if got := isCollectionPath(path); got != want {
			t.Errorf("%s: %v, want %v", path, got, want)
		}
	}
}
