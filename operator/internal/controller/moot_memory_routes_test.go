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
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	authorizationv1 "k8s.io/api/authorization/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/pkg/mootstore"
)

// These tests are for a Moot with no crews: its memory is reached by the namespace alone, so there is no
// Crew in the cluster to name, export through or write under.
const (
	emptyMootFact   = "/moot-memory/ns/facts/hardware/gpu0"
	emptyMootExport = "/moot-memory-export/ns"
	emptyMootImport = "/moot-memory-import/ns"
)

// emptyMootServer serves one Moot's store and has no Crew anywhere.
func emptyMootServer(store *memStore) (*ReportServer, *[]authorizationv1.ResourceAttributes) {
	asked := &[]authorizationv1.ResourceAttributes{}
	s := &ReportServer{
		Auth:   recordingAuth{asked: asked},
		Client: fake.NewClientBuilder().WithScheme(editScheme()).WithObjects(mootIn("ns")).Build(),
		Memory: fixedStore[MemoryExporter](store),
		Edit:   fixedStore[MemoryEditor](store),
	}
	return s, asked
}

func callEmptyMoot(s *ReportServer, method, path, body, token string) *httptest.ResponseRecorder {
	return edit(s, method, path, body, token)
}

func TestAMootWithNoCrewsExportsItsMemory(t *testing.T) {
	store := newMemStore(storeFacts()...)
	s, asked := emptyMootServer(store)
	rec := callEmptyMoot(s, http.MethodGet, emptyMootExport+"?report=true", "", goodToken)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"scope":"moot"`) ||
		!strings.Contains(rec.Body.String(), `"memories":3`) {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	// The caller is checked as a person who may get the namespace's crews: the right that makes the Moot
	// theirs in the Moot list. No crew is named, because there is none to name.
	want := authorizationv1.ResourceAttributes{
		Namespace: "ns", Verb: verbGet, Group: kubemootv1alpha1.GroupVersion.Group, Resource: crewsResource,
	}
	if len(*asked) != 1 || (*asked)[0] != want {
		t.Errorf("access checked = %+v, want %+v", *asked, want)
	}
	zip := callEmptyMoot(s, http.MethodGet, emptyMootExport, "", goodToken)
	if zip.Code != http.StatusOK || zip.Header().Get("Content-Type") != "application/zip" ||
		!strings.Contains(zip.Header().Get("Content-Disposition"), "moot-memory-ompi.zip") {
		t.Errorf("zip: %d %v", zip.Code, zip.Header())
	}
}

func TestTheMootsMemoryRoutesRefuseACallerWithoutAccessAndReadNothing(t *testing.T) {
	store := newMemStore(storeFacts()...)
	s, _ := emptyMootServer(store)
	for _, c := range []struct{ method, path string }{
		{http.MethodGet, emptyMootExport},
		{http.MethodPut, emptyMootFact},
		{http.MethodDelete, emptyMootFact},
		{http.MethodDelete, "/moot-memory/ns"},
		{http.MethodPost, emptyMootImport},
	} {
		if rec := callEmptyMoot(s, c.method, c.path, bodyX, ""); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s with no token: %d, want 401", c.method, c.path, rec.Code)
		}
		if rec := callEmptyMoot(s, c.method, c.path, bodyX, "another-token"); rec.Code != http.StatusForbidden {
			t.Errorf("%s %s with a token that has no access: %d, want 403", c.method, c.path, rec.Code)
		}
	}
	if store.writes != 0 || len(store.audits) != 0 {
		t.Errorf("a refused caller changed the store: %d writes, audits %v", store.writes, store.audits)
	}
}

func TestTheMootsMemoryRoutesNameOnlyTheMootsScope(t *testing.T) {
	store := newMemStore(storeFacts()...)
	s, _ := emptyMootServer(store)
	for _, c := range []struct{ method, path string }{
		{http.MethodGet, emptyMootExport + "?scope=crew"},
		{http.MethodGet, emptyMootExport + "?scope=person"},
		{http.MethodPut, emptyMootFact + "?scope=crew"},
		{http.MethodDelete, emptyMootFact + "?scope=person"},
		{http.MethodDelete, "/moot-memory/ns?scope=crew"},
		{http.MethodPost, emptyMootImport + "?scope=crew"},
	} {
		if rec := callEmptyMoot(s, c.method, c.path, bodyX, goodToken); rec.Code != http.StatusBadRequest {
			t.Errorf("%s %s: %d, want 400: the route is the Moot's and never a crew's or a person's", c.method, c.path, rec.Code)
		}
	}
	if rec := callEmptyMoot(s, http.MethodGet, "/moot-memory-export/Not.A.Namespace", "", goodToken); rec.Code != http.StatusBadRequest {
		t.Errorf("a namespace that is not a DNS label: %d, want 400", rec.Code)
	}
	if store.writes != 0 || len(store.audits) != 0 {
		t.Errorf("a refused request reached the store: %d writes, audits %v", store.writes, store.audits)
	}
}

func TestAnEditOfAMootWithNoCrewsIsCheckedAgainstTheMootAndAudited(t *testing.T) {
	f := &fakeEditor{deleted: true, facts: 4}
	for _, c := range []struct{ method, path, body, call, audit string }{
		{http.MethodPut, emptyMootFact, `{"text":"shared"}`, "write moot/ " + gpuFact + " shared", "memory.write scope.moot,fact." + gpuFact},
		{http.MethodDelete, emptyMootFact, "", "delete moot/ " + gpuFact, "memory.delete scope.moot,fact." + gpuFact},
		{http.MethodDelete, "/moot-memory/ns", "", "clear moot/", "memory.clear scope.moot"},
	} {
		f.calls, f.audits = nil, nil
		s, asked := editServer(f)
		s.Client = fake.NewClientBuilder().WithScheme(editScheme()).WithObjects(mootIn("ns")).Build() // no Crew
		if rec := callEmptyMoot(s, c.method, c.path, c.body, goodToken); rec.Code != http.StatusOK {
			t.Fatalf("%s %s: %d %s", c.method, c.path, rec.Code, rec.Body)
		}
		checkMootAccess(t, *asked, "update", "ns")
		if len(f.calls) != 1 || !strings.HasPrefix(f.calls[0], c.call) {
			t.Errorf("%s: calls = %v, want %q", c.path, f.calls, c.call)
		}
		if len(f.audits) != 1 || f.audits[0] != callerSub+" "+c.audit {
			t.Errorf("%s: audit = %v, want %q", c.path, f.audits, c.audit)
		}
	}
}

func TestAMootWithNoCrewsExportsAndImportsItsMemoryIntoAnotherMoot(t *testing.T) {
	origin := newMemStore(storeFacts()...)
	s, _ := emptyMootServer(origin)
	archive := callEmptyMoot(s, http.MethodGet, emptyMootExport, "", goodToken)
	if archive.Code != http.StatusOK {
		t.Fatalf("export: %d %s", archive.Code, archive.Body)
	}
	target := newMemStore()
	t2, _ := emptyMootServer(target)
	dry := reportOf(t, callEmptyMoot(t2, http.MethodPost, emptyMootImport+"?dryRun=true", archive.Body.String(), goodToken))
	if dry.Scope != mootstore.ScopeMoot || dry.Counts.Accepted != 3 || target.writes != 0 {
		t.Fatalf("a dry run: %+v, %d writes", dry, target.writes)
	}
	done := reportOf(t, callEmptyMoot(t2, http.MethodPost, emptyMootImport, archive.Body.String(), goodToken))
	if done.Counts.Accepted != 3 || done.Counts.Refused != 0 || len(target.facts) != 3 {
		t.Fatalf("the import: %+v, %d facts held", done, len(target.facts))
	}
	checkRetryChangesNothing(t, t2, target, archive.Body.String())
}

// checkRetryChangesNothing imports the same archive again: nothing is written twice.
func checkRetryChangesNothing(t *testing.T, s *ReportServer, target *memStore, archive string) {
	t.Helper()
	again := reportOf(t, callEmptyMoot(s, http.MethodPost, emptyMootImport, archive, goodToken))
	if again.Counts.Accepted != 0 || again.Counts.Merged != 3 {
		t.Errorf("a second import: %+v", again.Counts)
	}
	if len(target.audits) == 0 || !strings.Contains(target.audits[0], "memory.import scope.moot") {
		t.Errorf("audit = %v", target.audits)
	}
}

func TestTheCrewRoutesStillNameACrewAndTheMootRoutesNeverReachACrewsScope(t *testing.T) {
	f := &fakeEditor{}
	s, _ := editServer(f)
	if rec := edit(s, http.MethodPut, factPath+"?scope=crew", bodyX, goodToken); rec.Code != http.StatusOK {
		t.Fatalf("crew route: %d", rec.Code)
	}
	if len(f.calls) != 1 || !strings.HasPrefix(f.calls[0], "write crew/pilot ") {
		t.Errorf("calls = %v", f.calls)
	}
}

func TestANamespaceNoMootOwnsIsNotToldToAnAnonymousCaller(t *testing.T) {
	f := &fakeEditor{}
	s, _ := editServer(f)
	s.Client = fake.NewClientBuilder().WithScheme(editScheme()).Build() // no Moot, no Crew
	for _, path := range []string{emptyMootFact, "/moot-memory/ns", emptyMootImport, "/memory/ns/pilot?scope=moot"} {
		method := http.MethodDelete
		if path == emptyMootImport {
			method = http.MethodPost
		}
		if rec := callEmptyMoot(s, method, path, bodyX, ""); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s with no token: %d, want 401, never an answer about which namespaces hold a Moot", path, rec.Code)
		}
		if rec := callEmptyMoot(s, method, path, bodyX, goodToken); rec.Code != http.StatusNotFound {
			t.Errorf("%s by a caller who may update every Moot, for a namespace none owns: %d, want 404", path, rec.Code)
		}
	}
	if len(f.calls) != 0 || len(f.audits) != 0 {
		t.Errorf("the store was reached: %v %v", f.calls, f.audits)
	}
}

func TestAMootThatCannotBeReadIsUnavailableNotRefused(t *testing.T) {
	f := &fakeEditor{}
	s, _ := editServer(f)
	s.Client = fake.NewClientBuilder().WithScheme(editScheme()).WithObjects(mootIn("ns")).
		WithInterceptorFuncs(failListing()).Build()
	if rec := callEmptyMoot(s, http.MethodDelete, "/moot-memory/ns", "", goodToken); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("status %d, want 503", rec.Code)
	}
}

// failListing is a client whose List fails, so no Moot can be found for a namespace.
func failListing() interceptor.Funcs {
	return interceptor.Funcs{List: func(context.Context, client.WithWatch, client.ObjectList, ...client.ListOption) error {
		return errors.New("the API server is not reachable")
	}}
}

func TestAnImportNamingAnotherNamespaceWritesOnlyToThePathsMoot(t *testing.T) {
	foreign := newMemStore(storeFacts()...)
	fs, _ := emptyMootServer(foreign)
	fs.Client = fake.NewClientBuilder().WithScheme(editScheme()).WithObjects(mootIn("other")).Build()
	archive := callEmptyMoot(fs, http.MethodGet, "/moot-memory-export/other", "", goodToken)
	if archive.Code != http.StatusOK {
		t.Fatalf("export: %d %s", archive.Code, archive.Body)
	}
	target := newMemStore()
	var asked []string
	s, _ := emptyMootServer(target)
	s.Edit = func(namespace string) MemoryEditor { asked = append(asked, namespace); return target }
	rep := reportOf(t, callEmptyMoot(s, http.MethodPost, emptyMootImport, archive.Body.String(), goodToken))
	if rep.Namespace != "ns" || rep.Counts.Accepted != 3 || len(target.facts) != 3 {
		t.Errorf("report %+v, %d facts", rep, len(target.facts))
	}
	for _, ns := range asked {
		if ns != "ns" {
			t.Errorf("the store of namespace %q was used for an import into ns", ns)
		}
	}
	if len(foreign.audits) != 0 || foreign.writes != 0 {
		t.Errorf("the namespace the bundle names was written to")
	}
}

func TestTheMootExportOfANamespaceNoMootOwnsIsNotFound(t *testing.T) {
	s, _ := emptyMootServer(newMemStore(storeFacts()...))
	s.Client = fake.NewClientBuilder().WithScheme(editScheme()).Build()
	if rec := callEmptyMoot(s, http.MethodGet, emptyMootExport, "", goodToken); rec.Code != http.StatusNotFound {
		t.Errorf("status %d, want 404", rec.Code)
	}
	if rec := callEmptyMoot(s, http.MethodGet, emptyMootExport, "", ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("anonymous: %d, want 401", rec.Code)
	}
}
