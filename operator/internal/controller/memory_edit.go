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
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"

	authorizationv1 "k8s.io/api/authorization/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/pkg/crewmemory"
	"github.com/kubemoot/kubemoot/operator/pkg/crewscope"
	"github.com/kubemoot/kubemoot/operator/pkg/mootstore"
)

// MemoryEditor edits one scope of the Moot's memory in the Moot store. The Moot store client is one.
// The operator edits the Moot's scope and a crew's, never a person's: a person's memory stays with the
// person, through the door's own export and erase.
type MemoryEditor interface {
	MemoryReader
	// Write adds or replaces one fact. The mode (mootstore.ModeAny, ModeAdd or ModeEdit) is checked by the
	// store in the same step as the write: ErrExists for an add of a fact that is there, ErrNoFact for an
	// edit of one that is not.
	Write(ctx context.Context, kind, ref, id, text string, attributes map[string]string, mode string) (mootstore.WriteResult, error)
	// DeleteFact removes one fact by id and reports whether there was one.
	DeleteFact(ctx context.Context, kind, ref, id string) (bool, error)
	// Forgotten returns the ids, of those asked about, the scope has a forgotten record for: an erasure
	// removed the fact, and the store does not take it back.
	Forgotten(ctx context.Context, kind, ref string, ids []string) ([]string, error)
	// EraseScope deletes every fact of one scope.
	EraseScope(ctx context.Context, kind, ref string) (mootstore.Erased, error)
	// AppendAudit records an action, content-free.
	AppendAudit(ctx context.Context, principal, action string, objects []string) error
}

// Actions the edit routes record in the store's audit trail.
const (
	auditMemoryWrite  = "memory.write"
	auditMemoryDelete = "memory.delete"
	auditMemoryClear  = "memory.clear"
)

// receiptRejected is the status of a write the store's data rule, or its forgotten records, refused.
const receiptRejected = "rejected"

// receiptAccepted is the status of a new fact the store took.
const receiptAccepted = "accepted"

// maxFactBody bounds an edit's request body.
const maxFactBody = 64 << 10

// factNamePattern is a topic or a key: the runtime's own conventions, narrowed so an id is always an
// audit object (printable, no space) and nothing that looks like a credential can ride in a name.
var factNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// mootsResource is the cluster-scoped resource the memory of a Moot is edited as.
const mootsResource = "moots"

// editAccess is the access an edit equals: update the Crew the memory is a crew's, or update the Moot
// when it is the Moot's (the cluster-scoped Moot that owns the namespace, by name: the "Moot owner"
// role grants it on one Moot). It is stricter than an export's get, because an edit changes what every
// agent of the scope recalls.
func (s *ReportServer) editAccess(r *http.Request) (authorizationv1.ResourceAttributes, error) {
	scope, err := requestCrewScope(r)
	if err != nil {
		return authorizationv1.ResourceAttributes{}, err
	}
	kind, ok := requestScopeKind(r)
	if !ok {
		return authorizationv1.ResourceAttributes{}, fmt.Errorf("scope is crew or moot; a person's memory is the person's, through the door")
	}
	attrs := authorizationv1.ResourceAttributes{
		Namespace: scope.Namespace, Verb: verbUpdate, Group: kubemootv1alpha1.GroupVersion.Group, Resource: crewsResource, Name: scope.Crew,
	}
	if kind == mootstore.ScopeMoot {
		// The read is of the manager's cached client, so an unauthenticated request costs no API server call.
		// Who owns the namespace is read here, before the caller is known, so a failure or a namespace no Moot
		// owns must not be answered: it would tell an anonymous caller which namespaces hold a Moot. Either
		// way the access names the namespace as the Moot's name, which only a rule that grants every Moot
		// admits, and editTarget answers 404 or 503 once the caller is.
		attrs.Namespace, attrs.Resource, attrs.Name = "", mootsResource, scope.Namespace
		if moot, err := mootOf(r.Context(), s.Client, scope.Namespace); err == nil && moot != nil {
			attrs.Name = moot.Name
		}
	}
	return attrs, nil
}

// editTarget resolves the store, the scope and the audit scope object of an edit, or answers the
// request itself and returns false.
func (s *ReportServer) editTarget(w http.ResponseWriter, r *http.Request) (MemoryEditor, string, string, bool) {
	namespace, crew := r.PathValue("namespace"), r.PathValue("crew")
	kind, _ := requestScopeKind(r) // validated by editAccess
	editor := s.Edit.of(namespace)
	if editor == nil {
		http.Error(w, "crew memory editing is not available", http.StatusServiceUnavailable)
		return nil, "", "", false
	}
	if kind == mootstore.ScopeMoot {
		return editor, kind, "", s.mootExists(w, r, namespace)
	}
	return editor, kind, crew, true
}

// mootExists answers the request itself when no Moot owns the namespace (404) or the owner cannot be read
// (503), after the caller has been checked.
func (s *ReportServer) mootExists(w http.ResponseWriter, r *http.Request, namespace string) bool {
	moot, err := mootOf(r.Context(), s.Client, namespace)
	switch {
	case err != nil:
		reportLog.Error(err, "could not read the Moot of a memory edit", "namespace", namespace)
		http.Error(w, "the Moot could not be read", http.StatusServiceUnavailable)
	case moot == nil:
		http.Error(w, "no Moot owns that namespace", http.StatusNotFound)
	default:
		return true
	}
	return false
}

// crewScopeExists is the state check of a write at write time: a crew's scope is written only while its
// Crew exists and is not being deleted. Update access to a Crew that is not there (a wildcard grant, a name
// granted ahead of the Crew) must not let anyone write into that name's scope, which a Crew created later
// would then inherit. The Crew is read from the API server, not the cache, so one created a moment ago is
// found.
//
// The check is NOT atomic with the write: the Crew can be deleted between the two. A write that lands in
// that gap is cleaned up by the Crew's finalizer, which erases the crew's scope as its last step, after the
// agents and the bus assets are gone (see eraseCrewScopeLast). It answers the request itself and returns
// false when the Crew is missing, going, or cannot be read. A delete or a clear stays allowed on any scope,
// so a stale scope can still be cleaned.
func (s *ReportServer) crewScopeExists(w http.ResponseWriter, r *http.Request, kind, ref string) bool {
	if kind == mootstore.ScopeMoot {
		return true
	}
	var reader client.Reader = s.Client
	if s.CrewReader != nil {
		reader = s.CrewReader
	}
	crew := &kubemootv1alpha1.Crew{}
	err := reader.Get(r.Context(), client.ObjectKey{Namespace: r.PathValue("namespace"), Name: ref}, crew)
	switch {
	case err == nil && crew.DeletionTimestamp.IsZero():
		return true
	case err == nil || apierrors.IsNotFound(err):
		http.Error(w, "no such Crew: its memory is written only while the Crew exists", http.StatusNotFound)
	default:
		reportLog.Error(err, "could not read the Crew of a memory write")
		http.Error(w, "the Crew could not be read", http.StatusBadGateway)
	}
	return false
}

func auditObject(kind, ref string) string {
	if kind == mootstore.ScopeMoot {
		return "scope.moot"
	}
	return "scope.crew." + ref
}

// recordEdit appends the content-free audit entry of an edit: the action, the scope and the fact's id,
// by the caller. An edit whose record cannot be written is reported, not hidden.
func (s *ReportServer) recordEdit(w http.ResponseWriter, r *http.Request, editor MemoryEditor, action string, objects ...string) bool {
	principal := componentOperator
	if c, ok := reportCallerFrom(r.Context()); ok {
		principal = c.identity.Subject
	}
	if err := editor.AppendAudit(r.Context(), principal, action, objects); err != nil {
		reportLog.Error(err, "could not record a memory edit", "action", action)
		http.Error(w, "the change was made but could not be recorded", http.StatusBadGateway)
		return false
	}
	return true
}

func writeEditJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(v)
}

// factRequest is the body of a write.
type factRequest struct {
	Text string `json:"text"`
	// Attributes are extra labels; topic and key are the path's, and learnedBy is the editor's.
	Attributes map[string]string `json:"attributes,omitempty"`
}

// factID is the id the runtime gives a fact: "<topic>/<key>". ok is false for a name outside the pattern.
func factID(r *http.Request) (id, topic, key string, ok bool) {
	topic, key = r.PathValue("topic"), r.PathValue("key")
	if !factNamePattern.MatchString(topic) || !factNamePattern.MatchString(key) {
		return "", "", "", false
	}
	return topic + "/" + key, topic, key, true
}

// serveMemoryWrite answers PUT /memory/{namespace}/{crew}/facts/{topic}/{key}?scope=crew|moot[&mode=add|edit]
// with {"text": "...", "attributes": {...}}: it adds the fact, or replaces the one with that topic and key,
// and answers the store's receipt {"status": "accepted|merged|replaced|rejected", "reason": ""}. mode=add
// answers 409 when the fact exists and mode=edit answers 404 when it does not, and neither writes then: the
// store checks the mode and writes in one atomic step.
// A fact the store's data rule refuses (a credential) answers 422 with the reason.
func (s *ReportServer) serveMemoryWrite(w http.ResponseWriter, r *http.Request) {
	id, topic, key, ok := factID(r)
	if !ok {
		http.Error(w, errFactName, http.StatusBadRequest)
		return
	}
	req, ok := readFactRequest(w, r)
	if !ok {
		return
	}
	mode, ok := writeModeOf(w, r)
	if !ok {
		return
	}
	editor, kind, ref, ok := s.editTarget(w, r)
	if !ok || !s.crewScopeExists(w, r, kind, ref) {
		return
	}
	receipt, err := editor.Write(r.Context(), kind, ref, id, strings.TrimSpace(req.Text), req.attributes(topic, key), mode)
	if err != nil {
		writeFailed(w, r, ref, err)
		return
	}
	if receipt.Status == receiptRejected {
		http.Error(w, "the store refused the fact: "+receipt.Reason, http.StatusUnprocessableEntity)
		return
	}
	if s.recordEdit(w, r, editor, auditMemoryWrite, auditObject(kind, ref), "fact."+id) {
		writeEditJSON(w, receipt)
	}
}

const (
	errFactName         = "a topic and a key are 1 to 64 letters, digits, dots, hyphens or underscores"
	errStoreUnreachable = "crew memory is not reachable"
)

// readFactRequest reads the body of a write, or answers 400.
func readFactRequest(w http.ResponseWriter, r *http.Request) (factRequest, bool) {
	var req factRequest
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxFactBody+1))
	if err != nil || len(raw) > maxFactBody || json.Unmarshal(raw, &req) != nil || strings.TrimSpace(req.Text) == "" {
		http.Error(w, `the body is {"text": "...", "attributes": {...}} with some text, at most 64 KiB`, http.StatusBadRequest)
		return factRequest{}, false
	}
	return req, true
}

// attributes are the fact's labels: the editor's extra ones, then the ones the operator sets, which win,
// so an administrator's edit is never taken for an agent's.
func (f factRequest) attributes(topic, key string) map[string]string {
	attrs := map[string]string{}
	for k, v := range f.Attributes {
		attrs[k] = v
	}
	attrs["topic"], attrs["key"] = topic, key
	crewmemory.MarkHumanWrite(attrs)
	return attrs
}

// serveMemoryDelete answers DELETE /memory/{namespace}/{crew}/facts/{topic}/{key}?scope=crew|moot with
// {"deleted": true|false}: false, and 404, when there was no such fact.
func (s *ReportServer) serveMemoryDelete(w http.ResponseWriter, r *http.Request) {
	id, _, _, ok := factID(r)
	if !ok {
		http.Error(w, errFactName, http.StatusBadRequest)
		return
	}
	editor, kind, ref, ok := s.editTarget(w, r)
	if !ok {
		return
	}
	deleted, err := editor.DeleteFact(r.Context(), kind, ref, id)
	if err != nil {
		failExport(w, crewscope.Scope{Namespace: r.PathValue("namespace"), Crew: ref}, err, errStoreUnreachable, http.StatusBadGateway)
		return
	}
	if !deleted {
		http.Error(w, "no such fact", http.StatusNotFound)
		return
	}
	if s.recordEdit(w, r, editor, auditMemoryDelete, auditObject(kind, ref), "fact."+id) {
		writeEditJSON(w, map[string]bool{"deleted": true})
	}
}

// serveMemoryClear answers DELETE /memory/{namespace}/{crew}?scope=crew|moot with {"facts": n}: every
// fact of the one scope is deleted, whatever its sources.
func (s *ReportServer) serveMemoryClear(w http.ResponseWriter, r *http.Request) {
	editor, kind, ref, ok := s.editTarget(w, r)
	if !ok {
		return
	}
	erased, err := editor.EraseScope(r.Context(), kind, ref)
	if err != nil {
		failExport(w, crewscope.Scope{Namespace: r.PathValue("namespace"), Crew: ref}, err, errStoreUnreachable, http.StatusBadGateway)
		return
	}
	if s.recordEdit(w, r, editor, auditMemoryClear, auditObject(kind, ref)) {
		writeEditJSON(w, map[string]int{"facts": erased.Facts})
	}
}

// writeModeOf reads ?mode=: add (the fact must not exist), edit (it must), or none (add or replace). The
// store applies it in the same step as the write, so a concurrent add and edit cannot both win. Any other
// value answers 400.
func writeModeOf(w http.ResponseWriter, r *http.Request) (string, bool) {
	switch mode := r.URL.Query().Get("mode"); mode {
	case mootstore.ModeAny, mootstore.ModeAdd, mootstore.ModeEdit:
		return mode, true
	}
	http.Error(w, "mode is add or edit", http.StatusBadRequest)
	return "", false
}

// writeFailed answers a write the store did not take: 409 for an add of a fact that is there, 404 for an
// edit of one that is not, and the store's own failure otherwise.
func writeFailed(w http.ResponseWriter, r *http.Request, ref string, err error) {
	switch {
	case errors.Is(err, mootstore.ErrExists):
		http.Error(w, "that fact already exists; use mode=edit to replace it", http.StatusConflict)
	case errors.Is(err, mootstore.ErrNoFact):
		http.Error(w, "no such fact; use mode=add to create it", http.StatusNotFound)
	default:
		failExport(w, crewscope.Scope{Namespace: r.PathValue("namespace"), Crew: ref}, err, errStoreUnreachable, http.StatusBadGateway)
	}
}
