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
	"net/http"
	"sort"

	authorizationv1 "k8s.io/api/authorization/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/pkg/identity"
)

// mootListAccess is the door of the Moot list: the right to list moots in the reports API group, which
// the chart grants every authenticated caller. What the caller then sees is decided per namespace by
// visibleMoots, so no cluster-wide get or list of moots is ever needed.
func mootListAccess(*http.Request) (authorizationv1.ResourceAttributes, error) {
	return authorizationv1.ResourceAttributes{Verb: verbList, Group: ReportsAPIGroup, Resource: mootsResource}, nil
}

// mayViewNamespace reports whether the caller may get the crews of the namespace, the right that makes
// a namespace "theirs" to see: the same RBAC that lets them read a crew.
func (s *ReportServer) mayViewNamespace(ctx context.Context, id *identity.Identity, namespace string) (bool, error) {
	return s.Auth.Allowed(ctx, id, authorizationv1.ResourceAttributes{
		Namespace: namespace, Verb: verbGet, Group: kubemootv1alpha1.GroupVersion.Group, Resource: crewsResource,
	})
}

// visibleMoots returns the Moots whose namespace the caller may get crews in, by name. A Moot with no
// namespace yet (refused or starting) is not listed: there is no namespace to check the caller against.
func (s *ReportServer) visibleMoots(ctx context.Context, id *identity.Identity) ([]kubemootv1alpha1.Moot, error) {
	all := &kubemootv1alpha1.MootList{}
	if err := s.Client.List(ctx, all); err != nil {
		return nil, err
	}
	allowed := map[string]bool{}
	visible := []kubemootv1alpha1.Moot{}
	for i := range all.Items {
		moot := all.Items[i]
		ns := moot.Status.Namespace
		if ns == "" {
			continue
		}
		ok, seen := allowed[ns]
		if !seen {
			var err error
			if ok, err = s.mayViewNamespace(ctx, id, ns); err != nil {
				return nil, err
			}
			allowed[ns] = ok
		}
		if ok {
			moot.TypeMeta = metav1.TypeMeta{Kind: "Moot", APIVersion: kubemootv1alpha1.GroupVersion.String()}
			moot.ManagedFields = nil
			visible = append(visible, moot)
		}
	}
	sort.Slice(visible, func(i, j int) bool { return visible[i].Name < visible[j].Name })
	return visible, nil
}

// mootListResponse is the answer of GET /moots (aggregated: /apis/reports.kubemoot.ai/v1alpha1/moots):
// a MootList of the Moots the caller may see, each the Moot as the operator holds it.
type mootListResponse struct {
	metav1.TypeMeta `json:",inline"`
	Items           []kubemootv1alpha1.Moot `json:"items"`
}

// serveMoots answers GET /moots with the Moots whose namespace the caller may get crews in.
func (s *ReportServer) serveMoots(w http.ResponseWriter, r *http.Request) {
	caller, ok := reportCallerFrom(r.Context())
	if !ok || caller.identity == nil {
		http.Error(w, errUnauthenticated.Error(), http.StatusUnauthorized)
		return
	}
	items, err := s.visibleMoots(r.Context(), caller.identity)
	if err != nil {
		reportLog.Error(err, "could not list the Moots for a caller")
		http.Error(w, "could not list the Moots", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(mootListResponse{
		TypeMeta: metav1.TypeMeta{Kind: "MootList", APIVersion: ReportsAPIGroup + "/" + ReportsAPIVersion}, Items: items,
	})
}
