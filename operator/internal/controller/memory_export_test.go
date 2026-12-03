/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package controller

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-logr/logr/funcr"
	authorizationv1 "k8s.io/api/authorization/v1"

	"github.com/kubemoot/kubemoot/operator/pkg/crewmemory/ompi"
	"github.com/kubemoot/kubemoot/operator/pkg/identity"
	"github.com/kubemoot/kubemoot/operator/pkg/mootstore"
)

const credentialValue = "Authorization: Bearer abcdefgh12345678"

// fakeOpener is a Moot store that serves namespace "ns" and answers an export with facts, or err.
type fakeOpener struct {
	facts []mootstore.Fact
	err   error
	// ns is the namespace the store serves; empty is "ns".
	ns string
	// asked records the scope of each export: kind and ref.
	asked *[][2]string
}

func (f fakeOpener) Namespace() string {
	if f.ns != "" {
		return f.ns
	}
	return "ns"
}

func (f fakeOpener) Export(_ context.Context, kind, ref string) ([]mootstore.Fact, error) {
	if f.asked != nil {
		*f.asked = append(*f.asked, [2]string{kind, ref})
	}
	return f.facts, f.err
}

// attrs are the attributes the agent runtime writes on a fact.
func attrs(topic, key string) map[string]string {
	return map[string]string{"topic": topic, "key": key, "learnedBy": "a"}
}

// crewFacts is what the store exports for the crew: a plain fact and one that holds a credential.
func crewFacts() []mootstore.Fact {
	at := time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)
	return []mootstore.Fact{
		{ID: "hardware/gpu0", Text: gpuModel, CreatedAt: at, UpdatedAt: at, Attributes: attrs("hardware", "gpu0")},
		{ID: "ops/login", Text: credentialValue, CreatedAt: at, UpdatedAt: at, Attributes: attrs("ops", "login")},
	}
}

// fakeAuth admits the one token it knows and refuses the rest the way reviewAuthorizer does.
type fakeAuth struct {
	allowed string
	err     error
	// operator is whether the caller may read other callers' conversations.
	operator bool
	// allowedErr fails Allowed only.
	allowedErr error
}

func (f fakeAuth) Authorize(_ context.Context, token string, _ authorizationv1.ResourceAttributes) (*identity.Identity, error) {
	switch {
	case f.err != nil:
		return nil, f.err
	case token == "":
		return nil, errUnauthenticated
	case token != f.allowed:
		return nil, errForbidden
	}
	return &identity.Identity{Issuer: identity.IssuerKubernetes, Subject: "dashboard"}, nil
}

func (f fakeAuth) Allowed(context.Context, *identity.Identity, authorizationv1.ResourceAttributes) (bool, error) {
	if f.allowedErr != nil {
		return false, f.allowedErr
	}
	return f.operator, f.err
}

const goodToken = "dashboard-token"

func serverWith(memory MemoryExporter) *ReportServer {
	return &ReportServer{Memory: fixedStore[MemoryExporter](memory), Auth: fakeAuth{allowed: goodToken}}
}

func getExport(s *ReportServer, query string, header ...string) *httptest.ResponseRecorder {
	mux := s.routes()
	req := httptest.NewRequest(http.MethodGet, "/memory-export/ns/c"+query, nil)
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func asDashboard(s *ReportServer, query string) *httptest.ResponseRecorder {
	return getExport(s, query, headerAuthorization, "Bearer "+goodToken)
}

func zipNames(t *testing.T, body []byte) []string {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(zr.File))
	for _, f := range zr.File {
		names = append(names, f.Name)
	}
	return names
}

func TestMemoryExportServesTheScreenedZip(t *testing.T) {
	rec := asDashboard(serverWith(fakeOpener{facts: crewFacts()}), "")
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/zip" {
		t.Fatalf("status = %d, type = %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	if got := len(zipNames(t, rec.Body.Bytes())); got != 2 {
		t.Errorf("zip has %d files, want the manifest and one memory", got)
	}
	if strings.Contains(rec.Body.String(), "abcdefgh12345678") {
		t.Error("the archive holds the credential")
	}
}

func TestMemoryExportRefusesAnUnscreenedRequestWhateverTheValue(t *testing.T) {
	for _, q := range []string{"?allowUnscreened=true", "?allowUnscreened=false", "?allowUnscreened=", "?report=true&allowUnscreened=true"} {
		rec := asDashboard(serverWith(fakeOpener{facts: crewFacts()}), q)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "kmctl") {
			t.Errorf("%s: status = %d, body = %q, want 400 pointing to kmctl", q, rec.Code, rec.Body.String())
		}
	}
}

func TestMemoryExportReportNamesWhatWasLeftOutNeverTheText(t *testing.T) {
	rec := asDashboard(serverWith(fakeOpener{facts: crewFacts()}), "?report=true")
	var report MemoryExportReport
	if err := json.Unmarshal(rec.Body.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if report.Memories != 1 || len(report.LeftOut) != 1 {
		t.Fatalf("report = %+v", report)
	}
	if !strings.Contains(report.LeftOut[0].Reason, "credential") || strings.Contains(rec.Body.String(), "abcdefgh12345678") {
		t.Errorf("left out = %+v", report.LeftOut[0])
	}
}

func TestMemoryExportRefusesACallerWithoutAccess(t *testing.T) {
	s := serverWith(fakeOpener{facts: crewFacts()})
	cases := map[string]struct {
		header []string
		want   int
	}{
		"no Authorization header":      {nil, http.StatusUnauthorized},
		"a non-bearer scheme":          {[]string{headerAuthorization, "Basic abc"}, http.StatusUnauthorized},
		"an empty bearer token":        {[]string{headerAuthorization, "Bearer "}, http.StatusUnauthorized},
		"a token that may not read it": {[]string{headerAuthorization, "Bearer other-pod"}, http.StatusForbidden},
	}
	for name, c := range cases {
		rec := getExport(s, "", c.header...)
		if rec.Code != c.want {
			t.Errorf("%s: status = %d, want %d", name, rec.Code, c.want)
		}
		if rec.Body.Len() > 0 && strings.Contains(rec.Body.String(), "RTX 5090") {
			t.Errorf("%s: the refusal carries memory", name)
		}
	}
}

func TestMemoryExportDoesNotReadMemoryBeforeTheCallerIsChecked(t *testing.T) {
	var asked [][2]string
	s := serverWith(fakeOpener{facts: crewFacts(), asked: &asked})
	getExport(s, "")
	if len(asked) != 0 {
		t.Error("the memory store was asked for an unauthenticated caller")
	}
}

func TestMemoryExportFailsClosed(t *testing.T) {
	cases := map[string]*ReportServer{
		"no authorizer":             {Memory: fixedStore[MemoryExporter](fakeOpener{facts: crewFacts()})},
		"no memory store":           {Auth: fakeAuth{allowed: goodToken}},
		"access review unavailable": {Memory: fixedStore[MemoryExporter](fakeOpener{facts: crewFacts()}), Auth: fakeAuth{err: errors.New("apiserver down")}},
	}
	for name, s := range cases {
		if rec := asDashboard(s, ""); rec.Code != http.StatusServiceUnavailable {
			t.Errorf("%s: status = %d, want 503", name, rec.Code)
		}
	}
}

func TestMemoryExportErrorsCarryNoKeyToTheClientOrTheLog(t *testing.T) {
	const keySecret = "ghp_abcdefghijklmnopqrstuvwxyz0123"
	var logged strings.Builder
	saved := exportLog
	exportLog = funcr.New(func(prefix, args string) { logged.WriteString(prefix + args + "\n") }, funcr.Options{})
	defer func() { exportLog = saved }()

	opener := fakeOpener{err: fmt.Errorf("fact %s: server went away", keySecret)}
	for _, q := range []string{"", "?report=true"} {
		rec := asDashboard(serverWith(opener), q)
		if rec.Code < 500 {
			t.Fatalf("%s: status = %d, want a server error", q, rec.Code)
		}
		if body := rec.Body.String(); strings.Contains(body, keySecret) || strings.Contains(body, "server went away") {
			t.Errorf("%s: the body carries the cause: %q", q, body)
		}
	}
	if !strings.Contains(logged.String(), "crew memory") {
		t.Error("the failure was not logged")
	}
	if strings.Contains(logged.String(), keySecret) {
		t.Errorf("the log carries the key: %s", logged.String())
	}
}

func TestMemoryExportReportsAnUnreachableStore(t *testing.T) {
	if rec := asDashboard(serverWith(fakeOpener{err: errors.New("down")}), ""); rec.Code != http.StatusBadGateway {
		t.Errorf("status = %d, want 502", rec.Code)
	}
}

func TestMemoryExportRejectsAnInvalidScope(t *testing.T) {
	s := serverWith(fakeOpener{facts: crewFacts()})
	mux := s.routes()
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/memory-export/n.s/c", nil))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", rec.Code)
	}
}

func TestMemoryExportAsksTheStoreForTheScopeTheRequestNames(t *testing.T) {
	for name, tc := range map[string]struct {
		query string
		want  [2]string
	}{
		"the crew by default": {"", [2]string{mootstore.ScopeCrew, "c"}},
		"the crew by name":    {"?scope=crew", [2]string{mootstore.ScopeCrew, "c"}},
		"the Moot":            {"?scope=moot", [2]string{mootstore.ScopeMoot, ""}},
	} {
		var asked [][2]string
		query := "?report=true"
		if tc.query != "" {
			query = tc.query + "&report=true"
		}
		rec := asDashboard(serverWith(fakeOpener{facts: crewFacts(), asked: &asked}), query)
		if rec.Code != http.StatusOK || len(asked) != 1 || asked[0] != tc.want {
			t.Errorf("%s: status %d, asked %v, want %v", name, rec.Code, asked, tc.want)
			continue
		}
		var report MemoryExportReport
		if err := json.Unmarshal(rec.Body.Bytes(), &report); err != nil || report.Scope != tc.want[0] || report.Crew != tc.want[1] {
			t.Errorf("%s: report %+v (%v)", name, report, err)
		}
	}
}

func TestMemoryExportRefusesAPersonsScopeAndAnyOtherScope(t *testing.T) {
	var asked [][2]string
	s := serverWith(fakeOpener{facts: crewFacts(), asked: &asked})
	for _, q := range []string{"?scope=person", "?scope=person&ref=p1", "?scope=other"} {
		if rec := asDashboard(s, q); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "door") {
			t.Errorf("%s: status %d, body %q, want 400 pointing to the door", q, rec.Code, rec.Body.String())
		}
	}
	if len(asked) != 0 {
		t.Errorf("the store was asked for %v", asked)
	}
}

func TestMemoryExportWithNoStoreIsUnavailable(t *testing.T) {
	s := &ReportServer{Auth: fakeAuth{allowed: goodToken}}
	if rec := asDashboard(s, ""); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want 503", rec.Code)
	}
}

func TestMemoryExportAsksTheStoreOfTheCrewsOwnNamespace(t *testing.T) {
	var asked []string
	s := &ReportServer{Auth: fakeAuth{allowed: goodToken}, Memory: func(namespace string) MemoryExporter {
		asked = append(asked, namespace)
		return fakeOpener{facts: crewFacts()}
	}}
	if rec := asDashboard(s, ""); rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if len(asked) != 1 || asked[0] != "ns" {
		t.Errorf("stores asked for: %v, want the crew's own namespace", asked)
	}
}

// The route a dashboard and kmctl call serves OMPI: every file of the zip is a memory object or the
// manifest and conforms to the spec's schema, for the crew's scope and the Moot's alike.
func TestTheExportRouteServesOnlyOMPIThatConformsToTheSpec(t *testing.T) {
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	expires := at.Add(24 * time.Hour)
	facts := []mootstore.Fact{{ID: "hardware/gpu0", Text: gpuModel, CreatedAt: at, UpdatedAt: at, ExpiresAt: &expires,
		Attributes: attrs("hardware", "gpu0")}}
	for _, query := range []string{"", "?scope=crew", "?scope=moot"} {
		rec := asDashboard(serverWith(fakeOpener{facts: facts}), query)
		if rec.Code != http.StatusOK {
			t.Fatalf("%q: status %d", query, rec.Code)
		}
		manifests, memories := checkZipIsOMPI(t, query, rec.Body.Bytes())
		if manifests != 1 || memories != 1 {
			t.Errorf("%q: %d manifests and %d memories among %v", query, manifests, memories, zipNames(t, rec.Body.Bytes()))
		}
	}
}

const gpuModel = "RTX 5090"

// checkZipIsOMPI validates every file of the export zip and counts the manifests and the memories.
func checkZipIsOMPI(t *testing.T, query string, body []byte) (manifests, memories int) {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(rc)
		_ = rc.Close()
		switch {
		case f.Name == ompi.ManifestFile:
			manifests++
			if err := ompi.ValidateManifest(data); err != nil {
				t.Errorf("%q manifest: %v", query, err)
			}
		case strings.HasPrefix(f.Name, ompi.MemoriesDir+"/"):
			memories++
			if err := ompi.ValidateMemory(data); err != nil {
				t.Errorf("%q %s: %v", query, f.Name, err)
			}
			if !strings.Contains(strings.ReplaceAll(string(data), " ", ""), `"valid_until":"2026-12-02T09:00:00Z"`) {
				t.Errorf("%q %s: the fact expires and says nothing: %s", query, f.Name, data)
			}
		}
	}
	return manifests, memories
}
