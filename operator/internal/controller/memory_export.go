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
	"net/http"
	"time"

	authorizationv1 "k8s.io/api/authorization/v1"

	"github.com/kubemoot/kubemoot/operator/pkg/crewmemory"
	"github.com/kubemoot/kubemoot/operator/pkg/crewmemory/ompi"
	"github.com/kubemoot/kubemoot/operator/pkg/crewscope"
	"github.com/kubemoot/kubemoot/operator/pkg/mootstore"
	"github.com/kubemoot/kubemoot/operator/pkg/secretscreen"
)

// MemoryReader reads one scope of the Moot's memory from the Moot store: the one Export every memory
// interface of the operator shares.
type MemoryReader interface {
	// Export returns every live fact of one scope.
	Export(ctx context.Context, kind, ref string) ([]mootstore.Fact, error)
}

// MemoryExporter exports one scope of the Moot's memory from the Moot store. The Moot store client is
// one. The operator may export the Moot's scope and a crew's, never a person's: a person's export
// is the door's, which has authenticated that person.
type MemoryExporter interface {
	MemoryReader
	// Namespace is the Moot's namespace the store serves.
	Namespace() string
}

// LeftOutEntry is one entry an export did not include: its key, or an opaque id
// when the key itself holds a credential, and the reason. It never carries a
// fact's text.
type LeftOutEntry struct {
	Key    string `json:"key"`
	Reason string `json:"reason"`
}

// MemoryExportReport is the selection report of one export: how many memory
// objects it holds and which entries were left out. Crew is empty for the Moot's scope.
type MemoryExportReport struct {
	Namespace string         `json:"namespace"`
	Scope     string         `json:"scope"`
	Crew      string         `json:"crew"`
	Memories  int            `json:"memories"`
	LeftOut   []LeftOutEntry `json:"leftOut"`
}

// memoryExportReport summarizes an export for display.
func memoryExportReport(scope crewscope.Scope, kind string, exp ompi.Export) MemoryExportReport {
	left := make([]LeftOutEntry, 0, len(exp.Skipped))
	for _, o := range exp.Skipped {
		left = append(left, LeftOutEntry{Key: o.Key, Reason: o.Reason})
	}
	return MemoryExportReport{
		Namespace: scope.Namespace, Scope: kind, Crew: scope.Crew, Memories: len(exp.Memories), LeftOut: left,
	}
}

// serveMemoryExport answers GET /memory-export/{namespace}/{crew}: one scope of the Moot's memory as
// the same OMPI export kmoot writes, as a zip, or with report=true the selection report as JSON. The
// scope is the crew's (the default, scope=crew) or the Moot's (scope=moot), which every crew of the
// Moot shares. A person's scope is refused: it leaves through the door, for that person. The export
// is always screened: a fact that holds a credential is left out, and a request for allowUnscreened
// is refused. It is served behind gate: the caller must present a bearer token whose identity may get
// the Crew.
func (s *ReportServer) serveMemoryExport(w http.ResponseWriter, r *http.Request) {
	scope, _ := requestCrewScope(r) // validated by memoryExportAccess
	q := r.URL.Query()
	if q.Has("allowUnscreened") {
		http.Error(w, "an unscreened export is not available here; use kubectl kmoot", http.StatusBadRequest)
		return
	}
	kind, ok := requestScopeKind(r)
	if !ok {
		http.Error(w, "scope is crew or moot (moot on a route with no crew); a person's memory is exported through the door",
			http.StatusBadRequest)
		return
	}
	store := s.Memory.of(scope.Namespace)
	if store == nil {
		http.Error(w, "crew memory export is not available", http.StatusServiceUnavailable)
		return
	}
	if mootOnly(r) && !s.mootExists(w, r, scope.Namespace) {
		return
	}
	ref, exportScope := scope.Crew, scope
	if kind == mootstore.ScopeMoot {
		ref, exportScope = "", crewscope.Scope{Namespace: scope.Namespace}
	}
	facts, err := store.Export(r.Context(), kind, ref)
	if err != nil {
		failExport(w, scope, err, "crew memory is not reachable", http.StatusBadGateway)
		return
	}
	res := crewmemory.FromStore(scope.Namespace, kind, ref, facts)
	exp, files, err := ompi.ExportFiles(res, exportScope, false, ompi.Options{ExportedAt: time.Now()})
	if err != nil {
		failExport(w, scope, err, "crew memory export failed", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if q.Get("report") == valueTrue {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(memoryExportReport(exportScope, kind, exp))
		return
	}
	writeMemoryExportZip(w, exportScope, files)
}

// exportScopeOf is the scope a request names; empty is the crew's. A person's scope is not on offer.
func exportScopeOf(param string) (string, bool) {
	switch param {
	case "", mootstore.ScopeCrew:
		return mootstore.ScopeCrew, true
	case mootstore.ScopeMoot:
		return mootstore.ScopeMoot, true
	}
	return "", false
}

// writeMemoryExportZip answers with the export files as a zip download.
func writeMemoryExportZip(w http.ResponseWriter, scope crewscope.Scope, files map[string][]byte) {
	archive, err := ompi.Archive(files)
	if err != nil {
		failExport(w, scope, err, "crew memory export failed", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	name := scope.Crew
	if name == "" {
		name = "moot"
	}
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%s-memory-ompi.zip", name))
	_, _ = w.Write(archive)
}

// exportLog is the log of export failures, memory and conversation.
var exportLog = reportLog

// failExport answers with a fixed message and logs the cause redacted, for a memory or a
// conversation export. An error from the store can carry a store key, and a key that holds
// a credential is exactly what the export hides behind an opaque id, so the cause reaches
// neither the client nor the log as it is.
func failExport(w http.ResponseWriter, scope crewscope.Scope, cause error, message string, status int) {
	exportLog.Error(errors.New(secretscreen.Redact(cause.Error())), message,
		"namespace", scope.Namespace, "crew", scope.Crew)
	http.Error(w, message, status)
}

// memoryExportAccess is the access a memory export equals: get the Crew it is of.
func memoryExportAccess(r *http.Request) (authorizationv1.ResourceAttributes, error) {
	scope, err := requestCrewScope(r)
	if err != nil {
		return authorizationv1.ResourceAttributes{}, err
	}
	if mootOnly(r) {
		return mootViewAccess(scope.Namespace), nil
	}
	return crewAccess(scope), nil
}

// mootOnly reports whether a request is for the Moot's memory alone: its route names no crew, so the
// memory is reachable on a Moot that has none.
func mootOnly(r *http.Request) bool { return r.PathValue("crew") == "" }

// requestCrewScope is the namespace and crew a request names. A Moot-only route names no crew, and its
// scope carries the namespace alone.
func requestCrewScope(r *http.Request) (crewscope.Scope, error) {
	if mootOnly(r) {
		namespace := r.PathValue("namespace")
		return crewscope.Scope{Namespace: namespace}, crewscope.ValidNamespace(namespace)
	}
	return crewscope.New(r.PathValue("namespace"), r.PathValue("crew"))
}

// requestScopeKind is the memory scope a request names. A Moot-only route is the Moot's whatever the
// scope parameter, which may only repeat it; a crew route reads the parameter (the crew's by default).
func requestScopeKind(r *http.Request) (string, bool) {
	param := r.URL.Query().Get("scope")
	if mootOnly(r) {
		return mootstore.ScopeMoot, param == "" || param == mootstore.ScopeMoot
	}
	return exportScopeOf(param)
}
