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
	"reflect"
	"slices"
	"strings"
	"testing"

	authorizationv1 "k8s.io/api/authorization/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/pkg/identity"
	"github.com/kubemoot/kubemoot/operator/pkg/mootstore"
)

// fakeEditor records what the edit routes ask of the store.
type fakeEditor struct {
	calls      []string
	audits     []string
	attributes map[string]string
	receipt    string
	deleted    bool
	facts      int
	err        error
	auditErr   error
	existing   []mootstore.Fact
	forgotten  []string
}

// Write stands for the store: it applies the mode against the fact it holds, in the one call, as the store does.
func (f *fakeEditor) Write(_ context.Context, kind, ref, id, text string, attrs map[string]string, mode string) (mootstore.WriteResult, error) {
	f.calls = append(f.calls, "write "+kind+"/"+ref+" "+id+" "+text+" mode="+mode)
	if err := f.modeError(id, mode); err != nil {
		return mootstore.WriteResult{}, err
	}
	f.attributes = attrs
	status := f.receipt
	if status == "" {
		status = receiptAccepted
	}
	return mootstore.WriteResult{Status: status, Reason: "looks like a credential"}, f.err
}

func (f *fakeEditor) modeError(id, mode string) error {
	exists := slices.ContainsFunc(f.existing, func(x mootstore.Fact) bool { return x.ID == id })
	switch {
	case mode == mootstore.ModeAdd && exists:
		return mootstore.ErrExists
	case mode == mootstore.ModeEdit && !exists:
		return mootstore.ErrNoFact
	}
	return nil
}

func (f *fakeEditor) Export(context.Context, string, string) ([]mootstore.Fact, error) {
	f.calls = append(f.calls, "export")
	return f.existing, f.err
}

func (f *fakeEditor) Forgotten(_ context.Context, kind, ref string, ids []string) ([]string, error) {
	f.calls = append(f.calls, "forgotten "+kind+"/"+ref)
	var out []string
	for _, id := range ids {
		if slices.Contains(f.forgotten, id) {
			out = append(out, id)
		}
	}
	return out, f.err
}

func (f *fakeEditor) DeleteFact(_ context.Context, kind, ref, id string) (bool, error) {
	f.calls = append(f.calls, "delete "+kind+"/"+ref+" "+id)
	return f.deleted, f.err
}

func (f *fakeEditor) EraseScope(_ context.Context, kind, ref string) (mootstore.Erased, error) {
	f.calls = append(f.calls, "clear "+kind+"/"+ref)
	return mootstore.Erased{Facts: f.facts}, f.err
}

func (f *fakeEditor) AppendAudit(_ context.Context, principal, action string, objects []string) error {
	f.audits = append(f.audits, principal+" "+action+" "+strings.Join(objects, ","))
	return f.auditErr
}

// recordingAuth admits the good token and records the access each request was checked against.
type recordingAuth struct {
	asked *[]authorizationv1.ResourceAttributes
}

func (a recordingAuth) Authorize(_ context.Context, token string, attrs authorizationv1.ResourceAttributes) (*identity.Identity, error) {
	switch token {
	case "":
		return nil, errUnauthenticated
	case goodToken:
		*a.asked = append(*a.asked, attrs)
		return &identity.Identity{Issuer: identity.IssuerKubernetes, Subject: callerSub}, nil
	}
	return nil, errForbidden
}

func (a recordingAuth) Allowed(context.Context, *identity.Identity, authorizationv1.ResourceAttributes) (bool, error) {
	return false, nil
}

func editServer(editor MemoryEditor) (*ReportServer, *[]authorizationv1.ResourceAttributes) {
	asked := &[]authorizationv1.ResourceAttributes{}
	s := &ReportServer{Auth: recordingAuth{asked: asked},
		Client: fake.NewClientBuilder().WithScheme(editScheme()).WithObjects(mootIn("ns"), existingPilotCrew()).Build()}
	if editor != nil {
		s.Edit = fixedStore(editor)
	}
	return s, asked
}

func edit(s *ReportServer, method, path, body string, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if token != "" {
		req.Header.Set(headerAuthorization, "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	s.routes().ServeHTTP(rec, req)
	return rec
}

const factPath = "/memory/ns/pilot/facts/hardware/gpu0"

const (
	notJSON   = "nope"
	bodyX     = `{"text":"x"}`
	keyAttr   = "key"
	oldText   = "old"
	gpuFact   = "hardware/gpu0"
	callerSub = "alice@example.org"
)

func TestAWriteAddsTheFactAsTheRuntimeNamesItAndIsAudited(t *testing.T) {
	f := &fakeEditor{}
	s, asked := editServer(f)
	rec := edit(s, http.MethodPut, factPath+"?scope=crew", `{"text":" RTX 5090 ","attributes":{"note":"x","topic":"ignored","learnedBy":"gpu-analyst","writerKind":"agent"}}`, goodToken)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "accepted") {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if len(f.calls) != 1 || f.calls[0] != "write crew/pilot "+gpuFact+" RTX 5090 mode=" {
		t.Errorf("calls = %v", f.calls)
	}
	want := map[string]string{"topic": "hardware", keyAttr: "gpu0", "note": "x", "learnedBy": "administrator", "writerKind": "human"}
	if !reflect.DeepEqual(f.attributes, want) {
		t.Errorf("attributes = %v, want %v: the path names the topic and key, an edit says who wrote it and that a person did, whatever the body claims", f.attributes, want)
	}
	if len(f.audits) != 1 || f.audits[0] != callerSub+" memory.write scope.crew.pilot,fact."+gpuFact {
		t.Errorf("audit = %v: the action, the scope, the fact's id and the caller, and no text", f.audits)
	}
	checkAccess(t, *asked, "update", "crews", "pilot")
}

// checkAccess checks that the one request was authorized as verb on the resource named name in "ns".
func checkAccess(t *testing.T, asked []authorizationv1.ResourceAttributes, verb, resource, name string) {
	t.Helper()
	if len(asked) != 1 {
		t.Fatalf("checked %d times, want once", len(asked))
	}
	got := asked[0]
	if got.Verb != verb || got.Resource != resource || got.Name != name || got.Namespace != "ns" {
		t.Errorf("checked against %+v, want %s on %s %s", got, verb, resource, name)
	}
}

// checkMootAccess checks that the one request was authorized as verb on the cluster-scoped Moot that owns
// the namespace, by that Moot's name (the "Moot owner" role grants it on one Moot).
func checkMootAccess(t *testing.T, asked []authorizationv1.ResourceAttributes, verb, mootName string) {
	t.Helper()
	if len(asked) != 1 {
		t.Fatalf("checked %d times, want once", len(asked))
	}
	got := asked[0]
	if got.Verb != verb || got.Resource != mootsResource || got.Name != mootName || got.Namespace != "" || got.Group != kubemootv1alpha1.GroupVersion.Group {
		t.Errorf("checked against %+v, want %s on the cluster-scoped moots %s", got, verb, mootName)
	}
}

// existingPilotCrew is a Crew that exists, which is what a write to its scope needs.
func existingPilotCrew() *kubemootv1alpha1.Crew {
	return &kubemootv1alpha1.Crew{ObjectMeta: metav1.ObjectMeta{Name: "pilot", Namespace: "ns"}}
}

func editScheme() *runtime.Scheme {
	s := runtime.NewScheme()
	_ = kubemootv1alpha1.AddToScheme(s)
	return s
}

func TestAMootEditIsCheckedAgainstTheMootAndNamesTheMootsScope(t *testing.T) {
	f := &fakeEditor{deleted: true}
	for _, c := range []struct{ method, path, body string }{
		{http.MethodPut, factPath + "?scope=moot", `{"text":"shared"}`},
		{http.MethodDelete, factPath + "?scope=moot", ""},
		{http.MethodDelete, "/memory/ns/pilot?scope=moot", ""},
	} {
		s, asked := editServer(f)
		if rec := edit(s, c.method, c.path, c.body, goodToken); rec.Code != http.StatusOK {
			t.Fatalf("%s %s: %d %s", c.method, c.path, rec.Code, rec.Body)
		}
		checkMootAccess(t, *asked, "update", "ns")
	}
	for _, call := range f.calls {
		if !strings.Contains(call, "moot/") {
			t.Errorf("a Moot edit reached %q", call)
		}
	}
	for _, a := range f.audits {
		if !strings.Contains(a, "scope.moot") {
			t.Errorf("audit %q does not name the Moot's scope", a)
		}
	}
}

func TestADeleteRemovesOneFactAndSaysWhenThereWasNone(t *testing.T) {
	f := &fakeEditor{deleted: true}
	s, _ := editServer(f)
	if rec := edit(s, http.MethodDelete, factPath, "", goodToken); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"deleted":true`) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if len(f.audits) != 1 || !strings.Contains(f.audits[0], "memory.delete scope.crew.pilot,fact."+gpuFact) {
		t.Errorf("audit = %v", f.audits)
	}
	f.deleted, f.audits = false, nil
	if rec := edit(s, http.MethodDelete, factPath, "", goodToken); rec.Code != http.StatusNotFound {
		t.Errorf("a missing fact: %d", rec.Code)
	}
	if len(f.audits) != 0 {
		t.Errorf("an edit that changed nothing was audited: %v", f.audits)
	}
}

func TestAClearDeletesTheWholeScopeAndIsAudited(t *testing.T) {
	f := &fakeEditor{facts: 7}
	s, _ := editServer(f)
	rec := edit(s, http.MethodDelete, "/memory/ns/pilot?scope=crew", "", goodToken)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"facts":7`) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if len(f.calls) != 1 || f.calls[0] != "clear crew/pilot" {
		t.Errorf("calls = %v", f.calls)
	}
	if len(f.audits) != 1 || f.audits[0] != callerSub+" memory.clear scope.crew.pilot" {
		t.Errorf("audit = %v", f.audits)
	}
	// With no scope named, the crew's is the default, as for an export.
	f.calls = nil
	if rec := edit(s, http.MethodDelete, "/memory/ns/pilot", "", goodToken); rec.Code != http.StatusOK || f.calls[0] != "clear crew/pilot" {
		t.Errorf("default scope: %d %v", rec.Code, f.calls)
	}
}

func TestAPersonsMemoryIsRefusedOnEveryEditRoute(t *testing.T) {
	f := &fakeEditor{deleted: true}
	s, _ := editServer(f)
	for _, c := range []struct{ method, path, body string }{
		{http.MethodPut, factPath + "?scope=person", bodyX},
		{http.MethodDelete, factPath + "?scope=person", ""},
		{http.MethodDelete, "/memory/ns/pilot?scope=person", ""},
		{http.MethodDelete, "/memory/ns/pilot?scope=other", ""},
	} {
		rec := edit(s, c.method, c.path, c.body, goodToken)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "door") {
			t.Errorf("%s %s: %d %q, want 400 pointing to the door", c.method, c.path, rec.Code, rec.Body)
		}
	}
	if len(f.calls) != 0 || len(f.audits) != 0 {
		t.Errorf("the store was asked: %v %v", f.calls, f.audits)
	}
}

func TestEditsNeedACallerWhoMayUpdateTheCrew(t *testing.T) {
	f := &fakeEditor{deleted: true}
	s, _ := editServer(f)
	for _, c := range []struct{ method, path string }{
		{http.MethodPut, factPath}, {http.MethodDelete, factPath}, {http.MethodDelete, "/memory/ns/pilot"},
	} {
		if rec := edit(s, c.method, c.path, bodyX, ""); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s with no token: %d", c.method, c.path, rec.Code)
		}
		if rec := edit(s, c.method, c.path, bodyX, "someone-else"); rec.Code != http.StatusForbidden {
			t.Errorf("%s %s with a token that may not: %d", c.method, c.path, rec.Code)
		}
	}
	if len(f.calls) != 0 {
		t.Errorf("a refused caller reached the store: %v", f.calls)
	}
	noAuth := &ReportServer{Edit: fixedStore[MemoryEditor](f)}
	if rec := edit(noAuth, http.MethodDelete, "/memory/ns/pilot", "", goodToken); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("no authorizer fails closed: %d", rec.Code)
	}
}

func TestBadEditRequestsAreRefusedBeforeTheStoreIsAsked(t *testing.T) {
	f := &fakeEditor{}
	s, _ := editServer(f)
	long := strings.Repeat("a", 65)
	for name, c := range map[string]struct{ method, path, body string }{
		"no text":            {http.MethodPut, factPath, `{"text":"  "}`},
		"unparsable":         {http.MethodPut, factPath, notJSON},
		"a huge body":        {http.MethodPut, factPath, `{"text":"` + strings.Repeat("a", maxFactBody) + `"}`},
		"a topic with space": {http.MethodPut, "/memory/ns/pilot/facts/a%20b/key", bodyX},
		"a long key":         {http.MethodPut, "/memory/ns/pilot/facts/topic/" + long, bodyX},
		"a delete of a bad":  {http.MethodDelete, "/memory/ns/pilot/facts/.hidden/-k", ""},
		"a bad crew":         {http.MethodDelete, "/memory/ns/Bad%20Crew", ""},
	} {
		if rec := edit(s, c.method, c.path, c.body, goodToken); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d: %s", name, rec.Code, rec.Body)
		}
	}
	if len(f.calls) != 0 {
		t.Errorf("the store was asked: %v", f.calls)
	}
}

func TestTheStoresRefusalOfAFactIsPassedOnAndNotAudited(t *testing.T) {
	f := &fakeEditor{receipt: receiptRejected}
	s, _ := editServer(f)
	rec := edit(s, http.MethodPut, factPath, `{"text":"Authorization: Bearer abcdefgh12345678"}`, goodToken)
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "credential") {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if len(f.audits) != 0 {
		t.Errorf("a refused write was audited as a change: %v", f.audits)
	}
}

func TestAStoreThatCannotBeReachedOrRecordedIsReportedWithoutItsCause(t *testing.T) {
	s, _ := editServer(&fakeEditor{err: errors.New("dial tcp 10.0.0.1: secret-token-xyz refused")})
	rec := edit(s, http.MethodPut, factPath, bodyX, goodToken)
	if rec.Code != http.StatusBadGateway || strings.Contains(rec.Body.String(), "secret-token") {
		t.Errorf("%d %q: the cause must not reach the caller", rec.Code, rec.Body)
	}
	unaudited := &fakeEditor{auditErr: errors.New("audit down"), deleted: true}
	s, _ = editServer(unaudited)
	rec = edit(s, http.MethodDelete, factPath, "", goodToken)
	if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "could not be recorded") {
		t.Errorf("an edit with no record: %d %q", rec.Code, rec.Body)
	}
}

func TestEditingWithNoStoreIsUnavailable(t *testing.T) {
	s, _ := editServer(nil)
	if rec := edit(s, http.MethodDelete, "/memory/ns/pilot", "", goodToken); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want 503", rec.Code)
	}
}

func TestTheEditsAreServedOnTheAggregatedAPIUnderCrewsMemory(t *testing.T) {
	for pattern, want := range map[string]string{
		"PUT /memory/{namespace}/{crew}/facts/{topic}/{key}":    "/namespaces/{namespace}/crews/{crew}/memory/{topic}/{key}",
		"DELETE /memory/{namespace}/{crew}/facts/{topic}/{key}": "/namespaces/{namespace}/crews/{crew}/memory/{topic}/{key}",
		"DELETE /memory/{namespace}/{crew}":                     "/namespaces/{namespace}/crews/{crew}/memory",
	} {
		if aggregatedPaths[pattern] != want {
			t.Errorf("%s -> %q, want %q", pattern, aggregatedPaths[pattern], want)
		}
	}
}

func TestModeAddRefusesAFactThatExistsAndModeEditARefusesOneThatDoesNot(t *testing.T) {
	f := &fakeEditor{existing: []mootstore.Fact{{ID: gpuFact, Text: oldText}}}
	s, _ := editServer(f)
	if rec := edit(s, http.MethodPut, factPath+"?mode=add", `{"text":"new"}`, goodToken); rec.Code != http.StatusConflict {
		t.Errorf("add over an existing fact: %d", rec.Code)
	}
	if rec := edit(s, http.MethodPut, "/memory/ns/pilot/facts/hardware/gpu1?mode=edit", `{"text":"new"}`, goodToken); rec.Code != http.StatusNotFound {
		t.Errorf("edit of a missing fact: %d", rec.Code)
	}
	want := []string{"write crew/pilot hardware/gpu0 new mode=add", "write crew/pilot hardware/gpu1 new mode=edit"}
	if !slices.Equal(f.calls, want) {
		t.Fatalf("each write is one call to the store, whose mode check is atomic, and never an export first: %v", f.calls)
	}
	if len(f.audits) != 0 {
		t.Errorf("a refused write was audited: %v", f.audits)
	}
	if rec := edit(s, http.MethodPut, factPath+"?mode=edit", `{"text":"new"}`, goodToken); rec.Code != http.StatusOK {
		t.Errorf("edit of an existing fact: %d %s", rec.Code, rec.Body)
	}
	if rec := edit(s, http.MethodPut, "/memory/ns/pilot/facts/hardware/gpu1?mode=add", `{"text":"new"}`, goodToken); rec.Code != http.StatusOK {
		t.Errorf("add of a new fact: %d %s", rec.Code, rec.Body)
	}
	if rec := edit(s, http.MethodPut, factPath+"?mode=upsert", `{"text":"new"}`, goodToken); rec.Code != http.StatusBadRequest {
		t.Errorf("an unknown mode: %d", rec.Code)
	}
}

// Update access to a Crew that is not there must not write into that name's scope. Only the write goes
// through the state check: the Moot's scope has no Crew, and a stale crew scope can still be cleaned.
func TestAWriteToTheScopeOfACrewThatDoesNotExistIsRefusedAndNothingIsWritten(t *testing.T) {
	f := &fakeEditor{deleted: true, facts: 2}
	s, _ := editServer(f)
	const ghost = "/memory/ns/ghost/facts/hardware/gpu0"
	if rec := edit(s, http.MethodPut, ghost, bodyX, goodToken); rec.Code != http.StatusNotFound {
		t.Errorf("write to a missing crew: %d %s", rec.Code, rec.Body)
	}
	if rec := edit(s, http.MethodPut, ghost+"?mode=add", bodyX, goodToken); rec.Code != http.StatusNotFound {
		t.Errorf("add to a missing crew: %d", rec.Code)
	}
	if len(f.calls) != 0 || len(f.audits) != 0 {
		t.Fatalf("a refused write reached the store or the audit: %v %v", f.calls, f.audits)
	}
	if rec := edit(s, http.MethodPut, ghost+"?scope=moot", bodyX, goodToken); rec.Code != http.StatusOK {
		t.Errorf("the Moot's scope names no Crew: %d %s", rec.Code, rec.Body)
	}
	if rec := edit(s, http.MethodPut, factPath, bodyX, goodToken); rec.Code != http.StatusOK {
		t.Errorf("write to a crew that exists: %d %s", rec.Code, rec.Body)
	}
	for _, c := range []struct{ method, path string }{
		{http.MethodDelete, ghost}, {http.MethodDelete, "/memory/ns/ghost"},
	} {
		if rec := edit(s, c.method, c.path, "", goodToken); rec.Code != http.StatusOK {
			t.Errorf("%s %s cleans a stale scope: %d", c.method, c.path, rec.Code)
		}
	}
}

func TestAWriteWhenTheCrewCannotBeReadIsABadGatewayNotAGuess(t *testing.T) {
	f := &fakeEditor{}
	s, _ := editServer(f)
	s.Client = unreadableCrews(errors.New("apiserver down"))
	if rec := edit(s, http.MethodPut, factPath, bodyX, goodToken); rec.Code != http.StatusBadGateway || len(f.calls) != 0 {
		t.Errorf("%d %v: an unreadable Crew is neither a yes nor a no", rec.Code, f.calls)
	}
}

// unreadableCrews is a client whose Get of a Crew fails with err.
func unreadableCrews(err error) client.Client {
	return fake.NewClientBuilder().WithScheme(editScheme()).WithObjects(mootIn("ns")).
		WithInterceptorFuncs(interceptor.Funcs{
			Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
				if _, ok := obj.(*kubemootv1alpha1.Crew); ok {
					return err
				}
				return c.Get(ctx, key, obj, opts...)
			}}).Build()
}
