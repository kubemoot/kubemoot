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
	"sort"
	"strings"
	"testing"
	"time"

	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/pkg/mootstore"
)

// memStore is a Moot store in memory for the import tests: it keeps the facts it is given, answers the
// store's receipts as the store does, and records the audit.
type memStore struct {
	facts  map[string]mootstore.Fact
	writes int
	audits []string
	err    error
	reject string
	// forgotten is what the store keeps of an erasure: the ids of the facts it removed, no text.
	forgotten    map[string]bool
	forgottenErr error
}

func newMemStore(facts ...mootstore.Fact) *memStore {
	m := &memStore{facts: map[string]mootstore.Fact{}, forgotten: map[string]bool{}}
	for _, f := range facts {
		m.facts[f.ID] = f
	}
	return m
}

func (m *memStore) Namespace() string { return "ns" }

func (m *memStore) Export(context.Context, string, string) ([]mootstore.Fact, error) {
	out := make([]mootstore.Fact, 0, len(m.facts))
	for _, f := range m.facts {
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, m.err
}

func (m *memStore) Write(_ context.Context, _, _, id, text string, attrs map[string]string, _ string) (mootstore.WriteResult, error) {
	if m.err != nil {
		return mootstore.WriteResult{}, m.err
	}
	if m.forgotten[id] {
		return mootstore.WriteResult{Status: receiptRejected, Reason: storeReasonForgotten}, nil
	}
	if m.reject != "" {
		return mootstore.WriteResult{Status: receiptRejected, Reason: m.reject}, nil
	}
	m.writes++
	status := receiptAccepted
	if old, ok := m.facts[id]; ok {
		status = "replaced"
		if old.Text == text {
			status = "merged"
		}
	}
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	m.facts[id] = mootstore.Fact{ID: id, Text: text, Attributes: attrs, CreatedAt: at, UpdatedAt: at}
	return mootstore.WriteResult{Status: status}, nil
}

func (m *memStore) DeleteFact(_ context.Context, _, _, id string) (bool, error) {
	_, had := m.facts[id]
	if had {
		m.forgotten[id] = true
		delete(m.facts, id)
	}
	return had, nil
}

func (m *memStore) EraseScope(context.Context, string, string) (mootstore.Erased, error) {
	n := len(m.facts)
	for id := range m.facts {
		m.forgotten[id] = true
	}
	m.facts = map[string]mootstore.Fact{}
	return mootstore.Erased{Facts: n}, nil
}

func (m *memStore) Forgotten(_ context.Context, _, _ string, ids []string) ([]string, error) {
	if m.forgottenErr != nil {
		return nil, m.forgottenErr
	}
	var out []string
	for _, id := range ids {
		if m.forgotten[id] {
			out = append(out, id)
		}
	}
	return out, m.err
}

func (m *memStore) AppendAudit(_ context.Context, _, action string, objects []string) error {
	m.audits = append(m.audits, action+" "+strings.Join(objects, ","))
	return nil
}

// snapshot is each fact's text and who wrote it: for a fact written by an agent or an administrator, its
// learnedBy; for an imported one, the writer the origin claimed, since an import is written by the importer.
func (m *memStore) snapshot() map[string]string {
	out := map[string]string{}
	for id, f := range m.facts {
		writer := f.Attributes[attrLearnedBy]
		if f.Attributes["imported"] == "ompi" {
			writer = f.Attributes["importedWriter"]
		}
		out[id] = f.Text + "|" + writer
	}
	return out
}

const (
	adminWriter    = "administrator"
	brokenID       = "broken"
	goneID         = "gone"
	attrTopic      = "topic"
	notAnExport    = "hello"
	attrLearnedBy  = "learnedBy"
	scopeCrewQuery = "?scope=crew"
)

func importServer(t *testing.T, store *memStore, keepPeople bool) (*ReportServer, *[]string) {
	s, _ := editServer(store)
	s.Memory = fixedStore[MemoryExporter](store)
	if keepPeople {
		moot := &kubemootv1alpha1.Moot{ObjectMeta: metav1.ObjectMeta{Name: "ns"}, Status: kubemootv1alpha1.MootStatus{Namespace: "ns"},
			Spec: kubemootv1alpha1.MootSpec{Memory: &kubemootv1alpha1.MootMemory{
				PersonScope: &kubemootv1alpha1.PersonMemoryScope{Enabled: true}}}}
		s.Client = fake.NewClientBuilder().WithScheme(gatewayScheme(t)).WithObjects(moot, existingPilotCrew()).Build()
	}
	return s, &store.audits
}

func postImport(s *ReportServer, query string, body []byte, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/memory-import/ns/pilot"+query, strings.NewReader(string(body)))
	if token != "" {
		req.Header.Set(headerAuthorization, "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	s.routes().ServeHTTP(rec, req)
	return rec
}

func reportOf(t *testing.T, rec *httptest.ResponseRecorder) MemoryImportReport {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	var r MemoryImportReport
	if err := json.Unmarshal(rec.Body.Bytes(), &r); err != nil {
		t.Fatal(err)
	}
	return r
}

func exportZip(t *testing.T, store *memStore, scope string) []byte {
	t.Helper()
	rec := asDashboard(serverWith(store), "?scope="+scope)
	if rec.Code != http.StatusOK {
		t.Fatalf("export: %d %s", rec.Code, rec.Body)
	}
	return rec.Body.Bytes()
}

func storeFacts() []mootstore.Fact {
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	expires := time.Now().Add(90 * 24 * time.Hour)
	return []mootstore.Fact{
		{ID: gpuFact, Text: "RTX 5090", CreatedAt: at, UpdatedAt: at, ExpiresAt: &expires,
			Attributes: map[string]string{attrTopic: "hardware", keyAttr: "gpu0", attrLearnedBy: busScout}},
		{ID: "ops/policy", Text: "restores are tested monthly", CreatedAt: at, UpdatedAt: at,
			Attributes: map[string]string{attrTopic: "ops", keyAttr: "policy", attrLearnedBy: adminWriter}},
		{ID: "net/vlan", Text: "VLAN 50", CreatedAt: at, UpdatedAt: at},
	}
}

func TestExportThenImportIntoAnEmptyScopeGivesTheSameFacts(t *testing.T) {
	for _, scope := range []string{mootstore.ScopeCrew, mootstore.ScopeMoot} {
		source := newMemStore(storeFacts()...)
		target := newMemStore()
		s, audits := importServer(t, target, false)
		report := reportOf(t, postImport(s, "?scope="+scope, exportZip(t, source, scope), goodToken))
		if report.Counts.Accepted != 3 || report.Counts.Refused != 0 || report.DryRun {
			t.Fatalf("%s: %+v", scope, report)
		}
		sameFacts(t, scope, source, target)
		if len(*audits) != 1 || !strings.HasPrefix((*audits)[0], "memory.import ") ||
			!strings.Contains((*audits)[0], "count.accepted.3") {
			t.Errorf("%s: audit %v, want one memory.import with the counts", scope, *audits)
		}
	}
}

// sameFacts checks the target holds exactly the source's facts: the id, the text and the writer. A fact
// with no recorded writer has none after the round trip either.
func sameFacts(t *testing.T, scope string, source, target *memStore) {
	t.Helper()
	want, got := source.snapshot(), target.snapshot()
	if len(got) != len(want) {
		t.Errorf("%s: %d facts, want %d", scope, len(got), len(want))
	}
	for id, w := range want {
		if got[id] != w {
			t.Errorf("%s: %s = %q, want %q", scope, id, got[id], w)
		}
	}
}

func TestARepeatedImportChangesNothingAndRecordsNothing(t *testing.T) {
	archive := exportZip(t, newMemStore(storeFacts()...), "crew")
	target := newMemStore()
	s, audits := importServer(t, target, false)
	reportOf(t, postImport(s, scopeCrewQuery, archive, goodToken))
	writes := target.writes
	*audits = nil
	again := reportOf(t, postImport(s, scopeCrewQuery, archive, goodToken))
	if again.Counts.Merged != 3 || again.Counts.Accepted != 0 || target.writes != writes || len(*audits) != 0 {
		t.Errorf("a retry: %+v, %d writes, audit %v: retries must not duplicate or write", again.Counts, target.writes-writes, *audits)
	}
}

func TestADryRunReportsTheCountsAndChangesNothing(t *testing.T) {
	archive := exportZip(t, newMemStore(storeFacts()...), "crew")
	target := newMemStore(mootstore.Fact{ID: "net/vlan", Text: "VLAN 99", Attributes: map[string]string{}})
	s, audits := importServer(t, target, false)
	report := reportOf(t, postImport(s, scopeCrewQuery+"&dryRun=true", archive, goodToken))
	if !report.DryRun || report.Counts.Accepted != 2 || report.Counts.Replaced != 1 {
		t.Errorf("counts %+v, want 2 accepted and 1 replaced", report.Counts)
	}
	if target.writes != 0 || len(target.facts) != 1 || target.facts["net/vlan"].Text != "VLAN 99" || len(*audits) != 0 {
		t.Errorf("a dry run changed the scope: %d writes, %v, audit %v", target.writes, target.snapshot(), *audits)
	}
}

func TestAnImportReportsEveryRefusalWithItsReasonAndNoText(t *testing.T) {
	body := []byte(`{"memories":[
	 {"identifier":"ok","media_type":"text/plain","created_at":"2026-12-01T09:00:00Z","body":"fine"},
	 {"identifier":"secret","media_type":"text/plain","created_at":"2026-12-01T09:00:00Z","body":"Bearer abcdefghijklmnopqrstuvwxyz0123456789"},
	 {"identifier":"who","media_type":"text/plain","created_at":"2026-12-01T09:00:00Z","body":"x","provenance":[{"id":"user:sam","kind":"human"}]},
	 {"identifier":"gone","stub":true,"forgotten_at":"2026-11-30T10:00:00Z"},
	 {"identifier":"gone","media_type":"text/plain","created_at":"2026-12-01T09:00:00Z","body":"an older copy"},
	 {"identifier":"broken"}]}`)
	target := newMemStore()
	s, _ := importServer(t, target, false)
	rec := postImport(s, scopeCrewQuery, body, goodToken)
	report := reportOf(t, rec)
	if c := report.Counts; c.Accepted != 1 || c.Refused != 4 || c.Tombstones != 1 {
		t.Fatalf("counts %+v", c)
	}
	checkRefusals(t, report, map[string]string{"secret": "credential", "who": "people", goneID: "forgotten", brokenID: "invalid"})
	if strings.Contains(rec.Body.String(), "abcdefghijklmnop") || strings.Contains(rec.Body.String(), "an older copy") {
		t.Error("the receipt repeats a fact's text")
	}
	if _, restored := target.facts["imported/gone"]; restored || len(target.facts) != 1 {
		t.Errorf("the scope holds %v: a forgotten memory was restored", target.snapshot())
	}
}

func checkRefusals(t *testing.T, report MemoryImportReport, want map[string]string) {
	t.Helper()
	reasons := map[string]string{}
	for _, r := range report.Results {
		reasons[r.Identifier] = r.Status + ": " + r.Reason
	}
	for id, w := range want {
		if !strings.Contains(reasons[id], "refused: "+w) {
			t.Errorf("%s: %q, want a refusal naming %s", id, reasons[id], w)
		}
	}
}

func TestAMootThatKeepsPeopleTakesAPersonOnlyAsAPseudonym(t *testing.T) {
	body := []byte(`[{"identifier":"who","media_type":"text/plain","created_at":"2026-12-01T09:00:00Z","body":"x",` +
		`"provenance":[{"id":"user:sam","kind":"human","contribution":"authored"}]}]`)
	target := newMemStore()
	s, _ := importServer(t, target, true)
	if report := reportOf(t, postImport(s, scopeCrewQuery, body, goodToken)); report.Counts.Accepted != 1 {
		t.Fatalf("%+v", report)
	}
	attrs := target.facts["imported/who"].Attributes
	w := attrs["importedWriter"]
	if !strings.HasPrefix(w, "person-") || strings.Contains(w, "sam") {
		t.Errorf("writer %q, want a pseudonym", w)
	}
	if attrs[attrLearnedBy] != adminWriter {
		t.Errorf("learnedBy %q: an import is written by the administrator who imports, as an edit is", attrs[attrLearnedBy])
	}
}

func TestAStoreRefusalIsAReceiptLineNotAFailure(t *testing.T) {
	target := newMemStore()
	target.reject = "looks like a credential"
	s, audits := importServer(t, target, false)
	report := reportOf(t, postImport(s, scopeCrewQuery, memoryObject("fine"), goodToken))
	if report.Counts.Refused != 1 || !strings.Contains(report.Results[0].Reason, "the store refused") || len(*audits) != 0 {
		t.Errorf("%+v audit %v", report, *audits)
	}
}

func memoryObject(body string) []byte {
	return []byte(`[{"identifier":"a","media_type":"text/plain","created_at":"2026-12-01T09:00:00Z","body":"` + body + `"}]`)
}

func TestAnImportIsAuthorizedLikeAnEditAndRefusesAPersonsScope(t *testing.T) {
	target := newMemStore()
	s, _ := importServer(t, target, false)
	if rec := postImport(s, scopeCrewQuery, memoryObject("x"), ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("no token: %d", rec.Code)
	}
	if rec := postImport(s, scopeCrewQuery, memoryObject("x"), "someone-else"); rec.Code != http.StatusForbidden {
		t.Errorf("a caller who may not: %d", rec.Code)
	}
	rec := postImport(s, "?scope=person", memoryObject("x"), goodToken)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "door") {
		t.Errorf("person scope: %d %s", rec.Code, rec.Body)
	}
	if target.writes != 0 || len(target.facts) != 0 {
		t.Error("a refused caller or scope wrote facts")
	}
}

func TestAnImportChecksUpdateOnTheCrewOrTheMoot(t *testing.T) {
	for scope, resource := range map[string]string{mootstore.ScopeCrew: "crews", mootstore.ScopeMoot: mootsResource} {
		target := newMemStore()
		s, asked := editServer(target)
		req := httptest.NewRequest(http.MethodPost, "/memory-import/ns/pilot?scope="+scope+"&dryRun=true", strings.NewReader(string(memoryObject("x"))))
		req.Header.Set(headerAuthorization, "Bearer "+goodToken)
		rec := httptest.NewRecorder()
		s.routes().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", scope, rec.Code, rec.Body)
		}
		if scope == "moot" {
			checkMootAccess(t, *asked, "update", "ns")
			continue
		}
		checkAccess(t, *asked, "update", resource, selCrew)
	}
}

func TestBadImportRequestsAreRefusedBeforeTheStoreIsAsked(t *testing.T) {
	target := newMemStore()
	s, _ := importServer(t, target, false)
	future := `{"protocol_version":"9.0","profiles":["minimal"],"origin":"o","exported_at":"2026-12-01T00:00:00Z","selection":"snapshot","intent":"copy","media_types":["text/plain"]}`
	for name, c := range map[string]struct {
		query, body string
		want        int
	}{
		"not an export": {scopeCrewQuery, notAnExport, http.StatusBadRequest},
		"a bad dryRun":  {scopeCrewQuery + "&dryRun=maybe", "[]", http.StatusBadRequest},
		"a new version": {scopeCrewQuery, future, http.StatusUnprocessableEntity},
		"too large":     {scopeCrewQuery, strings.Repeat("a", maxImportBody+1), http.StatusRequestEntityTooLarge},
	} {
		if rec := postImport(s, c.query, []byte(c.body), goodToken); rec.Code != c.want {
			t.Errorf("%s: %d %s, want %d", name, rec.Code, rec.Body, c.want)
		}
	}
	if target.writes != 0 {
		t.Error("a bad request wrote")
	}
}

func TestAnUnreachableStoreIsAnErrorAndAMissingOneIsUnavailable(t *testing.T) {
	target := newMemStore()
	target.err = errors.New("dial tcp 10.0.0.1:8080: refused")
	s, _ := importServer(t, target, false)
	rec := postImport(s, scopeCrewQuery, memoryObject("x"), goodToken)
	if rec.Code != http.StatusBadGateway || strings.Contains(rec.Body.String(), "10.0.0.1") {
		t.Errorf("%d %q: the cause must not reach the client", rec.Code, rec.Body)
	}
	missing, _ := editServer(nil)
	if rec := postImport(missing, scopeCrewQuery, memoryObject("x"), goodToken); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("no store: %d", rec.Code)
	}
}

// An export taken before an erasure, imported after it, restores nothing: each memory is reported as
// forgotten, with no text, in a dry run and in a real one (Open Memory Protocol section 3.3.6).
func TestAnExportTakenBeforeAnErasureRestoresNothingAndReportsEachAsForgotten(t *testing.T) {
	for _, scope := range []string{mootstore.ScopeCrew, mootstore.ScopeMoot} {
		target := newMemStore(storeFacts()...)
		archive := exportZip(t, target, scope)
		if _, err := target.EraseScope(context.Background(), scope, ""); err != nil {
			t.Fatal(err)
		}
		s, audits := importServer(t, target, false)
		for _, query := range []string{"?scope=" + scope + "&dryRun=true", "?scope=" + scope} {
			checkAllForgotten(t, scope+query, postImport(s, query, archive, goodToken))
		}
		if target.writes != 0 || len(target.facts) != 0 || len(*audits) != 0 {
			t.Errorf("%s: an erased fact came back: %d writes, %v, audit %v", scope, target.writes, target.snapshot(), *audits)
		}
	}
}

// checkAllForgotten checks the receipt refuses all three facts of storeFacts as forgotten, without their text.
func checkAllForgotten(t *testing.T, label string, rec *httptest.ResponseRecorder) {
	t.Helper()
	report := reportOf(t, rec)
	if c := report.Counts; c.Refused != 3 || c.Accepted+c.Merged+c.Replaced != 0 {
		t.Fatalf("%s: counts %+v, want 3 refused", label, c)
	}
	for _, r := range report.Results {
		if r.Status != "refused" || !strings.HasPrefix(r.Reason, storeReasonForgotten) {
			t.Errorf("%s: %+v, want a refusal that says forgotten", label, r)
		}
	}
	for _, text := range []string{gpuModel, "restores are tested monthly", "VLAN 50"} {
		if strings.Contains(rec.Body.String(), text) {
			t.Errorf("%s: the receipt repeats a fact's text: %q", label, text)
		}
	}
}

// Only what was erased is refused: the facts the scope still holds, or never held, import as before.
func TestAnImportRefusesOnlyTheFactsTheScopeForgot(t *testing.T) {
	archive := exportZip(t, newMemStore(storeFacts()...), "crew")
	target := newMemStore(storeFacts()...)
	if ok, err := target.DeleteFact(context.Background(), "crew", "pilot", "ops/policy"); err != nil || !ok {
		t.Fatal(ok, err)
	}
	s, _ := importServer(t, target, false)
	report := reportOf(t, postImport(s, scopeCrewQuery, archive, goodToken))
	if c := report.Counts; c.Refused != 1 || c.Merged != 2 || c.Accepted != 0 {
		t.Fatalf("counts %+v, want 1 refused and 2 merged", c)
	}
	if _, back := target.facts["ops/policy"]; back {
		t.Error("the deleted fact came back")
	}
}

// A write the store rejects as forgotten, though the check before it did not know (an erasure in
// between), is reported the same way.
func TestAStoreRejectionAsForgottenIsReportedAsForgotten(t *testing.T) {
	target := newMemStore()
	target.reject = storeReasonForgotten
	s, _ := importServer(t, target, false)
	report := reportOf(t, postImport(s, scopeCrewQuery, memoryObject("fine"), goodToken))
	if report.Counts.Refused != 1 || !strings.HasPrefix(report.Results[0].Reason, "forgotten") {
		t.Errorf("%+v", report)
	}
}

func TestAnImportThatCannotAskWhatWasForgottenFailsInsteadOfWriting(t *testing.T) {
	target := newMemStore()
	target.forgottenErr = errors.New("store down")
	s, _ := importServer(t, target, false)
	if rec := postImport(s, scopeCrewQuery, memoryObject("fine"), goodToken); rec.Code == http.StatusOK || target.writes != 0 {
		t.Errorf("status %d, %d writes", rec.Code, target.writes)
	}
}
