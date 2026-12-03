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
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	authorizationv1 "k8s.io/api/authorization/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/pkg/identity"
)

// mayGetCrewsIn admits the good token and lets it get crews only in the namespaces it lists. It records
// every access it is asked about.
type mayGetCrewsIn struct {
	namespaces []string
	asked      *[]authorizationv1.ResourceAttributes
	err        error
}

func (a mayGetCrewsIn) Authorize(_ context.Context, token string, attrs authorizationv1.ResourceAttributes) (*identity.Identity, error) {
	if token != goodToken {
		return nil, errUnauthenticated
	}
	*a.asked = append(*a.asked, attrs)
	return &identity.Identity{Issuer: identity.IssuerKubernetes, Subject: callerSub}, nil
}

func (a mayGetCrewsIn) Allowed(_ context.Context, _ *identity.Identity, attrs authorizationv1.ResourceAttributes) (bool, error) {
	*a.asked = append(*a.asked, attrs)
	if a.err != nil {
		return false, a.err
	}
	return attrs.Resource == crewsResource && attrs.Verb == "get" && attrs.Name == "" && slices.Contains(a.namespaces, attrs.Namespace), nil
}

func mootListServer(t *testing.T, may []string, objs ...client.Object) (*ReportServer, *[]authorizationv1.ResourceAttributes) {
	t.Helper()
	asked := &[]authorizationv1.ResourceAttributes{}
	return &ReportServer{
		Auth:   mayGetCrewsIn{namespaces: may, asked: asked},
		Client: fake.NewClientBuilder().WithScheme(editScheme()).WithObjects(objs...).Build(),
	}, asked
}

func listMoots(t *testing.T, s *ReportServer, token string) (int, []string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/moots", nil)
	if token != "" {
		req.Header.Set(headerAuthorization, "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	s.routes().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		return rec.Code, nil
	}
	var body struct {
		Kind  string                  `json:"kind"`
		Items []kubemootv1alpha1.Moot `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Kind != "MootList" {
		t.Errorf("kind = %q", body.Kind)
	}
	names := []string{}
	for _, m := range body.Items {
		names = append(names, m.Name)
	}
	return rec.Code, names
}

func mootOwning(name, namespace string) *kubemootv1alpha1.Moot {
	m := mootIn(namespace)
	m.Name = name
	return m
}

// The Moot list is the caller's: only Moots whose namespace they may get crews in.
func TestTheMootListHoldsOnlyMootsWhoseNamespaceTheCallerMayViewCrewsIn(t *testing.T) {
	s, _ := mootListServer(t, []string{testNamespaceA},
		mootOwning(rjAlpha, testNamespaceA), mootOwning("beta", "team-b"), mootOwning("gamma", "team-c"))
	code, names := listMoots(t, s, goodToken)
	if code != http.StatusOK || !slices.Equal(names, []string{rjAlpha}) {
		t.Fatalf("status %d names %v, want only alpha", code, names)
	}
}

func TestTheMootListIsEmptyNotForbiddenWhenTheCallerMayViewNone(t *testing.T) {
	s, _ := mootListServer(t, nil, mootOwning(rjAlpha, testNamespaceA))
	code, names := listMoots(t, s, goodToken)
	if code != http.StatusOK || len(names) != 0 {
		t.Fatalf("status %d names %v", code, names)
	}
}

func TestTheMootListNeverShowsAMootWithNoNamespaceYet(t *testing.T) {
	refused := &kubemootv1alpha1.Moot{ObjectMeta: metav1.ObjectMeta{Name: mootTestRefused}}
	s, _ := mootListServer(t, []string{mootTestRefused, testNamespaceA}, refused, mootOwning(rjAlpha, testNamespaceA))
	if _, names := listMoots(t, s, goodToken); !slices.Equal(names, []string{rjAlpha}) {
		t.Fatalf("names %v", names)
	}
}

func TestTheMootListChecksEachNamespaceAsTheCallerOncePerNamespace(t *testing.T) {
	s, asked := mootListServer(t, []string{testNamespaceA}, mootOwning(rjAlpha, testNamespaceA), mootOwning("beta", "team-b"))
	listMoots(t, s, goodToken)
	crewChecks := map[string]int{}
	for _, a := range *asked {
		if a.Resource == crewsResource {
			crewChecks[a.Namespace]++
		}
	}
	if crewChecks[testNamespaceA] != 1 || crewChecks["team-b"] != 1 {
		t.Errorf("checks per namespace = %v", crewChecks)
	}
}

// The door check is the list right on the reports group: no cluster-wide get of moots is asked.
func TestTheMootListAsksTheReportsDoorAndNeverAClusterWideGrantOnMoots(t *testing.T) {
	s, asked := mootListServer(t, []string{testNamespaceA}, mootOwning(rjAlpha, testNamespaceA))
	listMoots(t, s, goodToken)
	if first := (*asked)[0]; first.Group != ReportsAPIGroup || first.Resource != mootsResource || first.Verb != verbList {
		t.Errorf("the gate asked %+v", first)
	}
	for _, a := range *asked {
		if a.Group == kubemootv1alpha1.GroupVersion.Group && a.Resource == mootsResource {
			t.Errorf("the list asked for a cluster-wide grant on moots: %+v", a)
		}
	}
}

func TestTheMootListNeedsACallerAndFailsClosedWhenTheCheckFails(t *testing.T) {
	s, _ := mootListServer(t, []string{testNamespaceA}, mootOwning(rjAlpha, testNamespaceA))
	if code, _ := listMoots(t, s, ""); code != http.StatusUnauthorized {
		t.Errorf("no token: %d", code)
	}
	failing, _ := mootListServer(t, nil, mootOwning(rjAlpha, testNamespaceA))
	failing.Auth = mayGetCrewsIn{asked: &[]authorizationv1.ResourceAttributes{}, err: errors.New("the API server is down")}
	// The gate's own check also asks Allowed? Authorize passes it; the per-namespace check then fails.
	if code, _ := listMoots(t, failing, goodToken); code != http.StatusServiceUnavailable {
		t.Errorf("a failed check: %d, want 503, never a full list", code)
	}
	broken := &ReportServer{Auth: s.Auth, Client: fake.NewClientBuilder().WithScheme(editScheme()).WithInterceptorFuncs(interceptor.Funcs{
		List: func(context.Context, client.WithWatch, client.ObjectList, ...client.ListOption) error {
			return errors.New("no list")
		},
	}).Build()}
	if code, _ := listMoots(t, broken, goodToken); code != http.StatusServiceUnavailable {
		t.Errorf("an unreadable list: %d", code)
	}
}

func TestTheMootListIsServedOnTheAggregatedAPIToo(t *testing.T) {
	if got := aggregatedPaths["GET /moots"]; got != "/moots" {
		t.Errorf("aggregated path = %q", got)
	}
	found := false
	for _, r := range reportsDiscovery().APIResources {
		if r.Name == mootsResource && !r.Namespaced && slices.Contains(r.Verbs, verbList) {
			found = true
		}
	}
	if !found {
		t.Error("the discovery document does not list the moots resource")
	}
}
