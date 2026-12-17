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
	"strings"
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

func TestARefusedNameSaysWhatIsOnOffer(t *testing.T) {
	seat := seatReq()
	seat.Templates = []string{"ghost"}
	sub := subcrewReq()
	sub.Definition = "ghost"
	cases := map[string]struct {
		req  FormationRequest
		objs []client.Object
		want []string
	}{
		"a template that does not exist": {
			req: seat, objs: seatObjects(),
			want: []string{"template ghost does not exist", "Templates on offer: " + poolTemplate},
		},
		"a definition that does not exist": {
			req: sub, objs: subcrewObjects(poolCrew(poolDefinition, "", false)),
			want: []string{"crew definition ghost does not exist", "Crew definitions on offer: " + poolDefinition},
		},
	}
	for name, c := range cases {
		d := AdmitRecruitment(context.Background(), mootFakeClient(t, c.objs...), poolMoot(nil), c.req)
		if d.Allowed {
			t.Fatalf("%s: admitted", name)
		}
		for _, w := range c.want {
			if !strings.Contains(d.Message, w) {
				t.Errorf("%s: the refusal %q does not hold %q", name, d.Message, w)
			}
		}
	}
}

func TestDescribeOptionsNamesEachWithItsDescription(t *testing.T) {
	if got := describeOptions(nil); got != "none" {
		t.Errorf("no options: %q", got)
	}
	got := describeOptions([]RecruitOption{{Name: "a", Description: "reads contracts"}, {Name: "b"}})
	if got != "a (reads contracts); b" {
		t.Errorf("options: %q", got)
	}
}
