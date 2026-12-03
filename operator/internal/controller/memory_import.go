/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package controller

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/pkg/crewmemory/ompi"
	"github.com/kubemoot/kubemoot/operator/pkg/crewscope"
	"github.com/kubemoot/kubemoot/operator/pkg/mootstore"
)

// auditMemoryImport is the action an import records in the store's audit trail, with the scope and the
// counts as object ids, never a fact's text.
const auditMemoryImport = "memory.import"

// maxImportBody bounds an import's request body: a zip of at most MaxObjects memories.
const maxImportBody = 16 << 20

const errImportBody = "the body is an OMPI export: the zip the export route answers, or its JSON"

// ImportCounts is what an import did, by the receipt's statuses (OMPI section 3.5.4).
type ImportCounts struct {
	Accepted int `json:"accepted"`
	Merged   int `json:"merged"`
	Replaced int `json:"replaced"`
	Refused  int `json:"refused"`
	// Tombstones is how many forget records the import carried. They are honored, not imported.
	Tombstones int `json:"tombstones"`
}

// ImportResult is one object's line of the receipt: its identifier, the status and, for a refusal, why.
// It never carries a fact's text.
type ImportResult struct {
	Identifier string `json:"identifier"`
	Status     string `json:"status"`
	Reason     string `json:"reason,omitempty"`
}

// MemoryImportReport is the answer of an import: the counts and the receipt of every object. A dry run
// reports what an import would do and changes nothing.
type MemoryImportReport struct {
	Namespace       string         `json:"namespace"`
	Scope           string         `json:"scope"`
	Crew            string         `json:"crew"`
	DryRun          bool           `json:"dryRun"`
	ProtocolVersion string         `json:"protocolVersion"`
	Counts          ImportCounts   `json:"counts"`
	Results         []ImportResult `json:"results"`
}

// serveMemoryImport answers POST /memory-import/{namespace}/{crew}?scope=crew|moot[&dryRun=true|false]
// with an OMPI export in the body (the zip the export answers, or its JSON) and the receipt of what it
// did. Each object is checked against the spec's required fields, refused when the Moot's data rule
// refuses it (a person named as a source while the Moot keeps nothing about people, a credential, an
// expired memory), refused when a tombstone says it was forgotten, and otherwise written as a fact the
// way an administrator's write is: accepted when new, merged when the text is the same, replaced when it
// is not. A person's scope is refused: a person imports their own memory through the door. A dry run
// reads the scope and reports; it writes and audits nothing. The caller must be allowed to update the
// Crew, or the Moot, like any edit.
func (s *ReportServer) serveMemoryImport(w http.ResponseWriter, r *http.Request) {
	dry, ok := dryRunOf(w, r)
	if !ok {
		return
	}
	editor, kind, ref, ok := s.editTarget(w, r)
	if !ok {
		return
	}
	bundle, ok := readImportBundle(w, r)
	if !ok {
		return
	}
	namespace := r.PathValue("namespace")
	existing, err := editor.Export(r.Context(), kind, ref)
	if err != nil {
		failExport(w, crewscope.Scope{Namespace: namespace, Crew: ref}, err, errStoreUnreachable, http.StatusBadGateway)
		return
	}
	plan := ompi.PlanImport(bundle, ompi.ImportOptions{PeopleKept: s.mootKeepsPeople(r, namespace), Now: time.Now()})
	report := MemoryImportReport{
		Namespace: namespace, Scope: kind, Crew: ref, DryRun: dry, ProtocolVersion: ompi.SpecVersion,
		Counts: ImportCounts{Tombstones: plan.Tombstones}, Results: []ImportResult{},
	}
	storeErr := s.applyImport(r, editor, kind, ref, plan, existingTexts(existing), dry, &report)
	if !dry && (report.Counts.Accepted+report.Counts.Replaced) > 0 {
		if !s.recordEdit(w, r, editor, auditMemoryImport, importAuditObjects(kind, ref, report.Counts)...) {
			return
		}
	}
	if storeErr != nil {
		failExport(w, crewscope.Scope{Namespace: namespace, Crew: ref}, storeErr, errStoreUnreachable, http.StatusBadGateway)
		return
	}
	writeEditJSON(w, report)
}

// dryRunOf reads dryRun, or answers 400.
func dryRunOf(w http.ResponseWriter, r *http.Request) (bool, bool) {
	switch r.URL.Query().Get("dryRun") {
	case "", valueFalse:
		return false, true
	case valueTrue:
		return true, true
	}
	http.Error(w, "dryRun is true or false", http.StatusBadRequest)
	return false, false
}

// readImportBundle reads and parses the body, or answers the request itself.
func readImportBundle(w http.ResponseWriter, r *http.Request) (ompi.Bundle, bool) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxImportBody))
	if err != nil {
		http.Error(w, errImportBody+", at most 16 MiB", http.StatusRequestEntityTooLarge)
		return ompi.Bundle{}, false
	}
	bundle, err := ompi.ParseBundle(raw)
	switch {
	case err == nil:
		return bundle, true
	case errors.Is(err, ompi.ErrTooLarge):
		http.Error(w, err.Error(), http.StatusRequestEntityTooLarge)
	case errors.Is(err, ompi.ErrUnsupportedVersion):
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
	default:
		http.Error(w, errImportBody+": "+err.Error(), http.StatusBadRequest)
	}
	return ompi.Bundle{}, false
}

func existingTexts(facts []mootstore.Fact) map[string]string {
	out := make(map[string]string, len(facts))
	for i := range facts {
		out[facts[i].ID] = facts[i].Text
	}
	return out
}

// applyImport carries out the plan one object at a time, filling the report. A real run writes only a
// fact that is new or whose text differs, so a retry changes nothing (OMPI section 3.5.4). It stops at the
// first store failure and returns it: what was written stays, and a retry completes the rest.
func (s *ReportServer) applyImport(
	r *http.Request, editor MemoryEditor, kind, ref string, plan ompi.Plan, existing map[string]string, dry bool,
	report *MemoryImportReport,
) error {
	forgotten, err := s.forgottenIDs(r, editor, kind, ref, plan)
	if err != nil {
		return err
	}
	for _, p := range plan.Objects {
		if p.Fact == nil {
			report.add(p.Identifier, ompi.StatusRefused, p.Reason)
			continue
		}
		if forgotten[p.Fact.ID] {
			report.add(p.Identifier, ompi.StatusRefused, reasonForgotten)
			continue
		}
		status := statusAgainst(existing, p.Fact)
		if !dry && status != ompi.StatusMerged {
			receipt, err := editor.Write(r.Context(), kind, ref, p.Fact.ID, p.Fact.Text, p.Fact.Attributes)
			if err != nil {
				return err
			}
			if receipt.Status == receiptRejected {
				report.add(p.Identifier, ompi.StatusRefused, refusalOf(receipt.Reason))
				continue
			}
		}
		report.add(p.Identifier, status, "")
	}
	return nil
}

// reasonForgotten is the receipt line of a memory the store erased. It names no text.
const reasonForgotten = "forgotten: an erasure removed this memory from the scope, and a forgotten memory is not restored"

// storeReasonForgotten is the reason the store rejects a write of an erased fact with.
const storeReasonForgotten = "forgotten"

// refusalOf is the receipt line of a write the store rejected.
func refusalOf(reason string) string {
	if reason == storeReasonForgotten {
		return reasonForgotten
	}
	return "the store refused the fact: " + ompi.Brief(reason)
}

// forgottenIDs asks the store which of the plan's fact ids the scope forgot, so a dry run and a real run
// report the same. It asks nothing when the plan has no fact.
func (s *ReportServer) forgottenIDs(r *http.Request, editor MemoryEditor, kind, ref string, plan ompi.Plan) (map[string]bool, error) {
	var ids []string
	for _, p := range plan.Objects {
		if p.Fact != nil {
			ids = append(ids, p.Fact.ID)
		}
	}
	out := map[string]bool{}
	if len(ids) == 0 {
		return out, nil
	}
	found, err := editor.Forgotten(r.Context(), kind, ref, ids)
	for _, id := range found {
		out[id] = true
	}
	return out, err
}

// statusAgainst is what writing the fact does to a scope that holds the existing texts.
func statusAgainst(existing map[string]string, f *ompi.PlannedFact) string {
	text, held := existing[f.ID]
	switch {
	case !held:
		return ompi.StatusAccepted
	case text == f.Text:
		return ompi.StatusMerged
	}
	return ompi.StatusReplaced
}

func (m *MemoryImportReport) add(identifier, status, reason string) {
	m.Results = append(m.Results, ImportResult{Identifier: identifier, Status: status, Reason: reason})
	switch status {
	case ompi.StatusAccepted:
		m.Counts.Accepted++
	case ompi.StatusMerged:
		m.Counts.Merged++
	case ompi.StatusReplaced:
		m.Counts.Replaced++
	default:
		m.Counts.Refused++
	}
}

// importAuditObjects are the content-free objects of the import's audit entry: the scope and the counts.
func importAuditObjects(kind, ref string, c ImportCounts) []string {
	return []string{
		auditObject(kind, ref),
		fmt.Sprintf("count.accepted.%d", c.Accepted), fmt.Sprintf("count.merged.%d", c.Merged),
		fmt.Sprintf("count.replaced.%d", c.Replaced), fmt.Sprintf("count.refused.%d", c.Refused),
		fmt.Sprintf("count.tombstones.%d", c.Tombstones),
	}
}

// mootKeepsPeople reports whether the namespace's Moot keeps data about people. A Moot that cannot be read
// keeps none: the default of the data rule.
func (s *ReportServer) mootKeepsPeople(r *http.Request, namespace string) bool {
	if s.Client == nil {
		return false
	}
	var moot kubemootv1alpha1.Moot
	key := types.NamespacedName{Namespace: namespace, Name: kubemootv1alpha1.MootName}
	if err := s.Client.Get(r.Context(), key, &moot); err != nil {
		if !apierrors.IsNotFound(err) {
			reportLog.Error(err, "could not read the Moot for an import", "namespace", namespace)
		}
		return false
	}
	return mootKeepsPeople(&moot)
}
