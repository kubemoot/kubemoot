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
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// The catalog names the pool's templates and the other standing crews, and nothing else.
func TestRecruitCatalogNamesPoolTemplatesAndOtherStandingCrews(t *testing.T) {
	unlabelled := poolTemplateAgent(false)
	unlabelled.Name = "outside-the-pool"
	member := recruitAgent("lead", recruitTable, recruitTool)
	deleting := poolCrew("going", "", false)
	deleting.DeletionTimestamp = &metav1.Time{Time: time.Now()}
	deleting.Finalizers = []string{"x"}
	objs := []client.Object{poolTemplateAgent(true), unlabelled, member, poolCrew(recruitTable, "", false),
		poolCrew(poolDefinition, "", false), poolCrew("tmp", recruitTable, true), deleting}
	c := mootFakeClient(t, objs...)
	got, err := buildRecruitCatalog(context.Background(), c, poolMoot(nil), poolNS, recruitTable)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Templates) != 1 || got.Templates[0].Name != poolTemplate {
		t.Errorf("templates %+v, want only the pool's %s", got.Templates, poolTemplate)
	}
	if len(got.Definitions) != 1 || got.Definitions[0].Name != poolDefinition {
		t.Errorf("definitions %+v, want only the standing %s", got.Definitions, poolDefinition)
	}
}

func TestRecruitCatalogOfAMootWithNoPoolIsEmpty(t *testing.T) {
	got, err := buildRecruitCatalog(context.Background(), mootFakeClient(t, poolTemplateAgent(true)), mootIn(poolNS), poolNS, recruitTable)
	if err != nil || len(got.Templates) != 0 || got.Templates == nil {
		t.Errorf("%+v %v, want an empty, non-nil list", got, err)
	}
}
