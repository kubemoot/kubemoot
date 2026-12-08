/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package mesh_test

import (
	"encoding/json"
	"os"
	"slices"
	"testing"

	"github.com/kubemoot/kubemoot/operator/pkg/mesh"
)

// placementUsage is testdata/placement-nats-usage.json: what the placement service uses on the bus.
type placementUsage struct {
	Publish   []string            `json:"publish"`
	Buckets   map[string][]string `json:"buckets"`
	Subscribe []string            `json:"subscribe"`
}

func loadUsage(t *testing.T, file string) placementUsage {
	t.Helper()
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var u placementUsage
	if err := json.Unmarshal(raw, &u); err != nil {
		t.Fatal(err)
	}
	return u
}

// expectedGrants spells out, without the operator's own helpers, what each usage entry needs.
func (u placementUsage) expectedGrants() []string {
	out := append([]string{}, u.Publish...)
	for b, ops := range u.Buckets {
		for _, op := range ops {
			switch op {
			case "watch":
				k := "KV_" + b
				out = append(out, "$JS.API.STREAM.INFO."+k, "$JS.API.DIRECT.GET."+k, "$JS.API.DIRECT.GET."+k+".>",
					"$JS.API.CONSUMER.CREATE."+k, "$JS.API.CONSUMER.CREATE."+k+".>",
					"$JS.API.CONSUMER.DELETE."+k+".>", "$JS.API.CONSUMER.INFO."+k+".>", "$JS.FC."+k+".>")
			case "write":
				out = append(out, "$KV."+b+".>")
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// The placement user holds exactly what the service uses: a missing grant refuses the service, an
// extra one widens a cluster-wide credential.
func TestPlacementUserHoldsExactlyWhatTheServiceUses(t *testing.T) {
	u := loadUsage(t, "testdata/placement-nats-usage.json")
	p := mesh.ClusterPermissions(mesh.ClusterPlacement)
	got := append([]string{}, p.Publish...)
	slices.Sort(got)
	want := u.expectedGrants()
	for _, s := range want {
		if !slices.Contains(got, s) {
			t.Errorf("the placement user cannot publish %q, which the placement service uses", s)
		}
	}
	for _, s := range got {
		if !slices.Contains(want, s) {
			t.Errorf("the placement user holds %q, which the placement service does not use", s)
		}
	}
	gotSub := append([]string{}, p.Subscribe...)
	slices.Sort(gotSub)
	wantSub := append([]string{}, u.Subscribe...)
	slices.Sort(wantSub)
	if !slices.Equal(gotSub, wantSub) {
		t.Errorf("placement subscribes to %v, the usage fixture says %v", gotSub, wantSub)
	}
	if want := mesh.ClusterInboxPrefix(mesh.ClusterPlacement) + ".>"; !slices.Contains(u.Subscribe, want) {
		t.Errorf("the fixture does not name the placement inbox %q", want)
	}
}
