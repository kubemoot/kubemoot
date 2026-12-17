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
	"sort"

	"sigs.k8s.io/controller-runtime/pkg/client"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// RecruitOption is one thing a coordinator may ask for, named as a request names it, with what its author said it is
// for. It holds no prompt, no tool and no credential.
type RecruitOption struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// RecruitCatalog is what a coordinator may ask for: the pool's templates (for a seat) and the namespace's other
// standing crews (for an independent sub-crew). A request for one that cannot be admitted (no baseline, a stale one,
// a tool beyond the crew's) is refused by the operator, so the catalog names candidates, not guarantees.
type RecruitCatalog struct {
	Templates   []RecruitOption `json:"templates"`
	Definitions []RecruitOption `json:"definitions"`
}

// buildRecruitCatalog reads the namespace: templates the Moot's pool selects and standing crews other than the
// coordinator's own, sorted by name so the record is stable.
func buildRecruitCatalog(ctx context.Context, c client.Reader, moot *kubemootv1alpha1.Moot, namespace, crewName string) (RecruitCatalog, error) {
	out := RecruitCatalog{Templates: []RecruitOption{}, Definitions: []RecruitOption{}}
	templates, err := recruitTemplates(ctx, c, moot, namespace)
	if err != nil {
		return out, err
	}
	definitions, err := recruitDefinitions(ctx, c, namespace, crewName)
	if err != nil {
		return out, err
	}
	out.Templates, out.Definitions = templates, definitions
	return out, nil
}

// recruitTemplates lists the live template Agents the Moot's pool selects, sorted by name.
func recruitTemplates(ctx context.Context, c client.Reader, moot *kubemootv1alpha1.Moot, namespace string) ([]RecruitOption, error) {
	agents := &kubemootv1alpha1.AgentList{}
	if err := c.List(ctx, agents, client.InNamespace(namespace)); err != nil {
		return nil, err
	}
	policy := moot.EffectiveCrews()
	out := []RecruitOption{}
	for i := range agents.Items {
		a := &agents.Items[i]
		if a.Spec.Template && a.DeletionTimestamp.IsZero() && templateSelected(policy.Templates, a) {
			out = append(out, RecruitOption{Name: a.Name, Description: a.Spec.Description})
		}
	}
	sortRecruitOptions(out)
	return out, nil
}

// recruitDefinitions lists the namespace's live standing crews other than the coordinator's own, sorted by name.
func recruitDefinitions(ctx context.Context, c client.Reader, namespace, crewName string) ([]RecruitOption, error) {
	crews := &kubemootv1alpha1.CrewList{}
	if err := c.List(ctx, crews, client.InNamespace(namespace)); err != nil {
		return nil, err
	}
	out := []RecruitOption{}
	for i := range crews.Items {
		cr := &crews.Items[i]
		if cr.Name != crewName && !cr.IsEphemeral() && cr.DeletionTimestamp.IsZero() {
			out = append(out, RecruitOption{Name: cr.Name, Description: cr.Spec.Description})
		}
	}
	sortRecruitOptions(out)
	return out, nil
}

func sortRecruitOptions(opts []RecruitOption) {
	sort.Slice(opts, func(i, j int) bool { return opts[i].Name < opts[j].Name })
}
